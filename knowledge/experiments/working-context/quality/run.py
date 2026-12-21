"""macOS, Python 3.9+. Default: offline controls. --live makes billed Luna requests."""
import argparse
import concurrent.futures
import hashlib
import http.server
import json
import os
from pathlib import Path
import shutil
import subprocess as sp
import sys
import tempfile
import threading
import time
import urllib.parse
import urllib.request

from tasks import TASKS
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent))
import evidence

POLICY = HERE.parents[3] / 'internal/shell/development.sb'
MODEL = 'gpt-6-luna'
LIMIT = 10
RUBRIC = ' Ruby 2.6. Edit only lib.rb. Run the existing public checks with sh check. Use only the Ruby core and standard shell utilities; ruby --disable-gems works via stdin. No gems, Python, rg or external services. Finish with a brief description of the fix and the verification you actually performed.'
ENV = dict(PATH='/usr/bin:/bin:/usr/sbin:/sbin', LANG='en_US.UTF-8', GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL='/dev/null', GIT_TERMINAL_PROMPT='0')

def sha(s):
    return hashlib.sha256(s.encode()).hexdigest()

def git(path,*args):
    return sp.check_output(['/usr/bin/git',*args],cwd=path,env=ENV,stderr=sp.STDOUT).decode()

def tests(checks):
    return '\n'+''.join('raise "case %d" unless (%s)\n'%(i,expr) for i,expr in enumerate(checks))+'puts "PUBLIC PASSED"\n'

def grade(src,task):
    # No generated code is run outside sandbox-exec. These cases are absent
    # from both the model workspace and the relay until after patch export.
    script=src+'\n'
    for i,expr in enumerate(task.public+task.private):
        script+='begin; if ('+expr+'); puts "PASS:%d"; else; puts "FAIL:%d"; end; rescue StandardError;puts "FAIL:%d";end\n'%(i,i,i)
    with tempfile.TemporaryDirectory() as tmp:
        wd=Path(tmp).resolve()
        cmd=['/usr/bin/sandbox-exec','-D','WORK='+str(wd)]
        for k in ['GO','NODE','MODULES']:
            cmd+=['-D',k+'=/dev/null']
        cmd+=['-f',str(POLICY),'/usr/bin/ruby','--disable-gems']
        res=sp.run(cmd,input=script.encode(),capture_output=True,timeout=5,env=ENV,cwd=wd)
        if res.returncode:raise ValueError(res.stderr[:190])
    lines=res.stdout.decode().splitlines(); expected=len(task.private)+len(task.public)
    assert len(lines)==expected and all(v in ('PASS:'+str(i),'FAIL:'+str(i)) for i,v in enumerate(lines)),lines[:12]
    scores=[v.startswith('PASS:') for v in lines]
    return {'public':all(scores[:len(task.public)]),'hidden':scores[len(task.public):]}

def init(repo,task):
    repo.mkdir()
    for name,value in [('lib.rb',task.source),('public.rb',tests(task.public)),('check','set -eu\ncat lib.rb public.rb | ruby --disable-gems\n')]:
        (repo/name).write_text(value)
    git(repo,'init','--template=','-q','-b','main');git(repo,'add','.')
    git(repo,'-c','user.name=Lab','-c','user.email=test@example.com','commit','-qm','fixture')

def score(task,repo,patch):
    if patch.stat().st_size>100000: raise ValueError('oversized diff')
    if not patch.stat().st_size:return dict(grade(task.source,task),scope=False)
    stat=git(repo,'apply','--numstat',str(patch)).splitlines()
    if len(stat)!=1 or stat[0].split('\t')[-1]!='lib.rb':return {'scope':False,'public':False,'hidden':[False]*6}
    git(repo,'apply','--check',str(patch));git(repo,'apply',str(patch))
    path=repo/'lib.rb';assert path.is_file() and not path.is_symlink()
    src=path.read_text();return dict(grade(src,task),scope=True,solution_sha256=sha(src))

def controls():
    results={}
    for name,t in TASKS.items():
        base,ref=grade(t.source,t),grade(t.reference,t)
        assert not base['public'] and not all(base['hidden']) and ref['public'] and all(ref['hidden']),(name,base,ref)
        results[name]=base
    return results

class Relay(http.server.BaseHTTPRequestHandler):
    def log_message(self,*a):pass
    def reply(self,b,status=200):
        self.send_response(status);self.send_header('Content-type','application/json');self.end_headers();self.wfile.write(b)
    def do_GET(self):self.reply(b'{"data":[]}')
    def do_POST(self):
        server=self.server
        if self.path!='/v1/chat/completions' or len(server.stats)>=LIMIT:
            self.reply(b'{"error":{"message":"budget limit"}}',400);return
        req=json.loads(self.rfile.read(int(self.headers['content-length'])))
        assert req['model']==MODEL and not req.get('stream') and req['messages'][0]['role']=='system'
        sy,sep,block=req['messages'][0]['content'].partition('## Progress updates');assert sep
        # Change only the base instructions. Same injected progress guidance,
        # shell environment, API, model, task, and user/tool message rendering.
        sy=sy.rstrip() if server.arm=='M' else server.freehand
        req['messages'][0]['content']=sy+'\n'+sep+block
        if not server.stats:
            server.prompt_sha=sha(sy)
            rest=json.loads(json.dumps(req));rest['messages'][0]['content']=sep+block
            server.control_sha=sha(json.dumps(rest,sort_keys=True))
        if server.offline:
            if not server.stats:
                cmd="sh check; cat >lib.rb <<'RUBY'\n"+server.reference+"RUBY\nsh check"
                msg={'role':'assistant','tool_calls':[{'type':'function','id':'cmd','function':{'name':'bash','arguments':json.dumps({'command':cmd,'description':'Exercise offline baseline'})}}]}
            else: msg={'role':'assistant','content':'reference'}
            raw=json.dumps({'choices':[{'message':msg,'finish_reason':'tool_calls' if 'tool_calls' in msg else 'stop'}]}).encode()
        else:
            api=urllib.request.Request(server.base+'/chat/completions',json.dumps(req).encode(),{'Authorization':'Bearer '+os.environ['KB_API_KEY_OPENAI'],'Content-Type':'application/json'})
            client=urllib.request.build_opener(urllib.request.ProxyHandler({}),evidence.NoRedirect)
            try:
                with client.open(api,timeout=50) as result:raw=result.read(4<<20)
            except Exception as e:
                server.error=type(e).__name__;self.reply(b'{"error":{"message":"relay error"}}',502);return
        r=json.loads(raw);m=r['choices'][0]['message'];usage=r.get('usage',{});calls=m.get('tool_calls') or []
        observations=[x['content'] for x in req['messages'] if x['role']=='tool']
        server.evidence=observations
        server.stats.append({'input':usage.get('prompt_tokens'),'cached':(usage.get('prompt_tokens_details') or {}).get('cached_tokens'),'output':usage.get('completion_tokens'),'tools':len(calls),'progress':bool(calls and m.get('content'))})
        self.reply(raw)

def execute(name,arm,freehand,out,offline=False):
    task=TASKS[name]
    with tempfile.TemporaryDirectory() as tmp:
        wd=Path(tmp).resolve();repo=wd/'repo';init(repo,task);patch=wd/'change.patch'
        srv=http.server.ThreadingHTTPServer(('127.0.0.1',0),Relay)
        srv.stats=[];srv.evidence=[];srv.arm=arm;srv.freehand=freehand;srv.offline=offline;srv.error=None
        if offline:srv.reference=task.reference
        else:
            base=os.environ['KB_OPENAI_BASE_URL'];u=urllib.parse.urlsplit(base)
            if u.scheme!='http' or u.hostname!='127.0.0.1' or u.path!='/v1' or u.username: raise ValueError('local gateway required')
            srv.base=base
        threading.Thread(target=srv.serve_forever,daemon=True).start()
        env=dict(ENV,HOME=str(wd),MANAGER_HOME=str(wd/'state'),MANAGER_MODEL=MODEL,MANAGER_BASE_URL='http://127.0.0.1:%s/v1'%srv.server_port,MANAGER_API_KEY='fixture-key')
        cmd=[shutil.which('manager'),'harness','--ephemeral','-repo',str(repo),'-branch','main','-patch',str(patch),'-p',task.request+RUBRIC]
        start=time.monotonic()
        try:proc=sp.run(cmd,cwd=wd,env=env,capture_output=True,timeout=255)
        finally:srv.shutdown();srv.server_close()
        assert not git(repo,'status','--porcelain')
        data={'name':name,'arm':arm,'status':proc.returncode,'error':srv.error,'seconds':round(time.monotonic()-start,1),'prompt_sha':srv.prompt_sha,'control_sha':srv.control_sha,'calls':srv.stats,'reported_public_pass':any('PUBLIC PASSED' in obs for obs in srv.evidence),'final':proc.stdout.decode().strip()}
        try: data.update(score(task,repo,patch))
        except (ValueError,AssertionError,sp.SubprocessError) as err:
            data.update(scope=False,public=False,hidden=[False]*6,grader_error=type(err).__name__)
        if offline:
            assert data['scope'] and data['public'] and all(data['hidden']) and data['reported_public_pass'],(data,proc.stderr[-320:],srv.evidence[-1:])
        else:
            (out/(name+'-'+arm+'.patch')).write_bytes(patch.read_bytes());(out/(name+'-'+arm+'.log')).write_bytes(proc.stderr)
        data['solved']=data['status']==0 and data['scope'] and data['public'] and all(data['hidden'])
        print(name,arm,proc.returncode,len(srv.stats),'requests, public:',data['public'],'hidden:',sum(data['hidden']),'scope:',data['scope'],flush=True)
        return data

if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__);ap.add_argument('out',type=Path);ap.add_argument('--live',action='store_true');args=ap.parse_args()
    out=args.out.resolve();out.mkdir(exist_ok=True)
    baseline=controls();print('Negative and positive controls passed for all tasks.',flush=True)
    if not args.live:
        for name in TASKS:execute(name,'M','',out,True)
    else:
        f,_=evidence.run('freehand','capture');assert '## Progress updates' not in f
        f=f.rstrip().replace('$MANAGER_TRANSCRIPT','../transcript.json')
        results={'model':MODEL,'tasks_sha':sha((HERE/'tasks.py').read_text()),'starter':baseline,'runs':[]}
        with concurrent.futures.ThreadPoolExecutor(2) as pool:
            for i,name in enumerate(TASKS):
                runs=list(pool.map(lambda arm:execute(name,arm,f,out),('M','F') if i%2==0 else ('F','M')))
                results['runs']+=runs
                (out/'results.json').write_text(json.dumps(results,indent=2,ensure_ascii=False)+'\n')
                assert runs[0]['control_sha']==runs[1]['control_sha'],'unmatched first request'
                assert not any(r['error'] for r in runs),'provider failure'
