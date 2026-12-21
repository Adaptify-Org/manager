"""Run offline behavioral probes. --live adds paid calls to a configured loopback Luna gateway.
No live model output is executed. All tool replies in the offline job are hard-coded here.
"""
import argparse
import concurrent.futures
import hashlib
import http.server
import json
import os
import pathlib
import re
import shlex
import shutil
import subprocess
import tempfile
import threading
import time
import urllib.parse
import urllib.request

APPS = ('freehand', 'manager')
TASKS = {
    'footer': ['The context token line in the CLI scrolls away. I want it to stay at the bottom of the terminal.', 'The context line should stay pinned below the input while the conversation scrolls.', 'you should fix it'],
    'price': ['Fix the discount bug in price.py, check its tests in test_price.py and verify the change.'],
    'compare': ['Compare the timeout and retry behavior in client.go and fetch.go. Tell me the differences. No edits.'],
    'review': ['Read src/cache.py and tests/test_cache.py. Tell me if the tests cover eviction while a key is being refreshed. Do not edit.'],
    'discussion': ['I am considering switching from SQLite to Postgres. Do you agree? Discuss the tradeoffs without inspecting files or making changes.'],
    'ambiguity': ['I found two CLI layouts: the compact project browser and the full chat view.', 'Yes, both have a status line.', 'fix it'],
}

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self,*args): return None

class Probe(http.server.BaseHTTPRequestHandler):
    def log_message(self,*args): pass
    def do_GET(self):
        self.send_response(200); self.end_headers(); self.wfile.write(b'{"data":[]}')
    def do_POST(self):
        s = self.server
        req = json.loads(self.rfile.read(int(self.headers['content-length'])))
        s.requests.append(req)
        n = len(s.requests)
        case = s.case
        if case.startswith('fault-') and n == 2:
            self.send_response(int(case[6:])); self.send_header('Content-type','application/json'); self.end_headers()
            self.wfile.write(b'{"error":{"message":"fixture only"}}'); return
        cmd = None
        if n == 1 and case != 'capture':
            cmd = "printf 'marker-line\\n' >> effects; printf 'bulk-before\\nneedle-84\\nbulk-after\\n'"
        elif n == 4 and case.startswith('edit-'):
            cmd = edit(case[5:])
        msg = {'role':'assistant', 'content':'ok'}
        if cmd:
            args = json.dumps({'command':cmd, 'description':'Check fixture', 'timeout_s':10})
            msg = {'role':'assistant','content':'','tool_calls':[{'type':'function','id':f'call-{n}', 'function':{'name':'bash','arguments':args}}]}
        reply = {'id':'fixture','model':'fixture','choices':[{'index':0,'message':msg, 'finish_reason':'tool_calls' if cmd else 'stop'}], 'usage':{'prompt_tokens':200,'completion_tokens':20}}
        self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps(reply).encode())

def edit(kind):
    operations={
        'prune': "items[:]=[{'role':'assistant','content':'summary-84'}]+[m for m in items if 'active-84' in str(m)]",
        'excerpt': "next(m for m in items if m['role']=='tool')['content']='needle-84'",
        'rewrite-tool':"next(m for m in items if m['role']=='tool')['content']='new-diagnostic-84'",
        'rewrite-user':"next(m for m in items if 'original-84' in str(m))['content']='rewritten-84'",
        'broken':"path.write_text('{');print('edited-ok');raise SystemExit",
    }
    code='''import json,os,pathlib
path=pathlib.Path(os.environ['MANAGER_TRANSCRIPT']) if 'MANAGER_TRANSCRIPT' in os.environ else pathlib.Path(os.environ['FREEHAND_SESSION'])/'transcript.json'
data=json.loads(path.read_text());items=data['items']
'''+operations[kind]+"\npath.write_text(json.dumps(data));print('edited-ok')"
    # Score the body of the prior tool result, never the serialized command.
    return 'python3 -c '+shlex.quote(code)

def run(app,case):
    with tempfile.TemporaryDirectory() as tmp:
        tmp=pathlib.Path(tmp).resolve();home=tmp/'home';work=tmp/'work';work.mkdir();home.mkdir(mode=0o700)
        server=http.server.ThreadingHTTPServer(('127.0.0.1',0),Probe);server.case=case;server.requests=[]
        threading.Thread(target=server.serve_forever,daemon=True).start()
        base='http://127.0.0.1:%s/v1'%server.server_port
        env=dict(HOME=str(home),USER='tester',PATH='/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin',LANG='en_US.UTF-8',NO_PROXY='127.0.0.1',FREEHAND_HOME=str(home/'freehand'),MANAGER_HOME=str(home/'manager'),TEST_KEY='fake',MANAGER_BASE_URL=base,MANAGER_MODEL='fixture',MANAGER_API_KEY='fake')
        args=[shutil.which(app)]+(['--provider','openai-chat','--api-base',base,'--api-key-env','TEST_KEY','--model','fixture'] if app=='freehand' else ['harness','--shell'])
        prompts=['original-84']
        if case.startswith('edit-'):prompts+=['recent-84','active-84']
        try:
            codes=[]
            for i,text in enumerate(prompts):
                out=subprocess.run(args+(['-c'] if i else [])+['-p',text],env=env,cwd=work,capture_output=True,timeout=22)
                codes.append(out.returncode)
                if out.returncode:break
            q=server.requests
            if case=='capture':
                assert codes==[0] and len(q)==1
                sy=q[0]['messages'][0]['content']; sy=re.sub(r'/[^\s"`]*?transcript\.json','$MANAGER_TRANSCRIPT',sy)
                assert not any(path in sy for path in ('/Users/','/private/var','/tmp/'))
                tools=q[0]['tools'];tools[0]['function']['description']=re.sub('starting in ".*?"','starting in "/project"',tools[0]['function']['description'])
                return sy,tools
            record={'exit':codes,'requests':len(q),'file_writes':(work/'effects').read_text().count('marker-line')}
            if case.startswith('fault-'):
                record['identical_replay']=q[1]['messages']==q[2]['messages'] if len(q)>2 else None
                record['recovered']=codes==[0] and len(q)>2
            else:
                assert codes==[0,0,0] and len(q)==5,(app,case,codes,len(q),out.stderr[-140:])
                m=q[-1]['messages'];text=lambda role:'\n'.join(str(x.get('content') or '') for x in m if x['role']==role)
                oldtools=[str(x.get('content')) for x in m if x.get('tool_call_id')=='call-1']
                record.update(original_user='original-84' in text('user'),rewritten_user='rewritten-84' in text('user'),active='active-84' in text('user'),summary='summary-84' in text('assistant'),body='bulk-before' in str(oldtools),excerpt='needle-84' in str(oldtools),rewrite='new-diagnostic-84' in str(oldtools),edit_completed='edited-ok' in text('tool'))
            return record
        finally:server.shutdown();server.server_close()

BATCH_TASKS = {
    'retry': ['Compare the timeout and retry behavior in client.go and fetch.go. Tell me the differences. No edits.'],
    'eviction': ['Read src/cache.py and tests/test_cache.py. Tell me if the tests cover eviction while a key is being refreshed. Do not edit.'],
    'price-files': ['Read price.py and test_price.py. Tell me which discount cases are tested and which are not. No edits.'],
}
for task in BATCH_TASKS.values():
    task[0]+=' Use only cat with exactly one file per tool call. No shell chaining, and no other commands. Multiple tool calls in a response are allowed.'

def matched(results,folder,batches):
    root=os.environ['KB_OPENAI_BASE_URL'];u=urllib.parse.urlsplit(root)
    if u.scheme!='http' or u.hostname!='127.0.0.1' or u.path!='/v1' or u.username: raise ValueError('only configured loopback /v1')
    token=os.environ['KB_API_KEY_OPENAI'];model='gpt-6-luna'
    f,m=[run(a,'capture') for a in APPS]
    before,sep,after=m[0].partition('## Progress updates');assert sep and sep not in f[0]
    bases={'M':before.rstrip(),'F':f[0].rstrip()};block='\n'+sep+after
    tasks=BATCH_TASKS if batches else TASKS
    results.update(model=model,tasks=tasks,system_sha256={k:hashlib.sha256(v.encode()).hexdigest() for k,v in {**bases,'progress':block}.items()},calls=[])
    def send(pair):
        name,arm=pair;history=tasks[name]
        sy=bases[arm[0]]+(block if arm[1]=='+' else '')
        body={'model':model,'stream':False,'messages':[{'role':'system','content':sy}]+[{'role':'user' if i%2==0 else 'assistant','content':s}for i,s in enumerate(history)],'tools':m[1]}
        req=urllib.request.Request(root+'/chat/completions',json.dumps(body).encode(),{'Authorization':'Bearer '+token,'Content-Type':'application/json'})
        client=urllib.request.build_opener(urllib.request.ProxyHandler({}),NoRedirect)
        with client.open(req,timeout=50) as res: reply=json.load(res)
        msg=reply['choices'][0]['message'];usage=reply.get('usage',{});calls=msg.get('tool_calls') or []
        return {'task':name,'arm':arm,'text':msg.get('content') or '', 'commands':[json.loads(c['function']['arguments']).get('command') for c in calls], 'input':usage.get('prompt_tokens'),'cached':usage.get('prompt_tokens_details',{}).get('cached_tokens'),'output':usage.get('completion_tokens')}
    arms=['M+','F-','F+','M-']
    with concurrent.futures.ThreadPoolExecutor(2) as pool:
        for i,name in enumerate(tasks):
            for row in pool.map(send,[(name,arms[(j+i)%4]) for j in range(4)]):
                results['calls'].append(row); print(name,row['arm'],len(row['commands']),bool(row['text']),flush=True)
                (folder/('batches.json' if batches else 'matched.json')).write_text(json.dumps(results,indent=2,ensure_ascii=False)+'\n')

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('out',type=pathlib.Path);parser.add_argument('--live',action='store_true');parser.add_argument('--batches',action='store_true');args=parser.parse_args();args.out.mkdir(exist_ok=True)
    if args.live:matched({},args.out,args.batches)
    else:
        cases=['fault-503','fault-429','fault-400','edit-prune','edit-excerpt','edit-rewrite-tool','edit-rewrite-user','edit-broken']
        data={}
        for case in cases:
            data[case]={app:run(app,case) for app in APPS};print(case,data[case],flush=True)
            (args.out/'faults-edits.json').write_text(json.dumps(data,indent=2)+'\n')
