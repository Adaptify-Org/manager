"""Controlled local-inference pilot. No forwarding, no execution of participant patches."""
import argparse
import http.client
import json
from pathlib import Path
import tempfile
import time
from types import SimpleNamespace

from prepare import NOTE, LIB, INTEREST, sha
from run import ROLE, carry, execute, require, signals
from steward import ENGINE, RESTORE, build_index, selected, study

MODEL='qwen3'
LIMIT=5
PLAN = {
    'retry': ('503 retry', 'A completed write is followed by a provider 503 and Retry-After: 11. Correct the expected total request count and number of lines on disk.',
              {'total_requests':3,'lines_on_disk':2}, {'total_requests':2,'lines_on_disk':1}),
    'restore': ('context restoration', 'Correct the expected active note after the context edit and the previous label present on the next request after /context restore.',
                {'active_note':'none','restored_label':'none'}, {'active_note':'keep green','restored_label':'older-label'}),
}
STEWARD = ('Your role is Environment Steward, responsible for making the Manager harness evidence easier for developers to discover and use. '
           'This is your work session. You may edit only guide.md, a short shared reference. The two study notes and their linked tests are available locally.')
GUIDE = '# Harness evidence\n\nStudy notes and code are available in this checkout.\n'

def changed(patch, name, before):
    # Only accept a single ordinary unified text diff for the named tracked file.
    # Do not use any path or shell command supplied by the participant.
    import difflib
    if not patch or len(patch)>16384: return None
    try: lines=patch.decode().splitlines(keepends=True)
    except UnicodeError: return None
    if len(lines)<6 or lines[0]!=f'diff --git a/{name} b/{name}\n' or not lines[1].startswith('index '): return None
    if lines[2:4]!=[f'--- a/{name}\n', f'+++ b/{name}\n']: return None
    after=''.join(line[1:] for line in lines[5:] if line.startswith((' ','+')))
    if list(difflib.unified_diff(before.splitlines(True),after.splitlines(True),'a/'+name,'b/'+name))!=lines[2:]: return None
    return after

def grade(patch, before, expected):
    result=changed(patch,'expect.json',before)
    if not result: return False
    try:
        data=json.loads(result,object_pairs_hook=lambda pairs:dict(pairs) if len(set(k for k,v in pairs))==len(pairs) else None)
    except (ValueError,RecursionError): return False
    return json.dumps(data,sort_keys=True)==json.dumps(expected,sort_keys=True)

class Meter:
    def __init__(self,port,key):
        self.port,self.key=port,key
        self.calls=[]
        self.seen=[]
        self.inspections=[]
    def __call__(self,req):
        require(len(self.calls)<LIMIT,'budget exceeded')
        row={'completed':False}
        self.calls.append(row)
        req.update(temperature=0,seed=19,max_tokens=512,cache_prompt=False)
        observed=[m['content'] for m in req['messages'] if m['role']=='tool']
        self.seen=observed
        c=http.client.HTTPConnection('127.0.0.1',self.port,timeout=40)
        try:
            c.request('POST','/v1/chat/completions',json.dumps(req),{'Content-Type':'application/json','Authorization':'Bearer '+self.key})
            response=c.getresponse()
            row['http']=response.status
            require(response.status==200, 'local runtime rejected request')
            data=response.read(1<<20)
        finally: c.close()
        obj=json.loads(data)
        msg=obj['choices'][0]['message']
        usage=obj['usage']
        row.update(completed=True,input=usage['prompt_tokens'],output=usage['completion_tokens'],
                   cached=usage.get('prompt_tokens_details',{}).get('cached_tokens'),finish=obj['choices'][0]['finish_reason'])
        for tool in msg.get('tool_calls') or []:
            try: command=json.loads(tool['function']['arguments'])['command']
            except (KeyError,ValueError,TypeError): continue
            self.inspections.append(sha(command.encode()))
        return data

def session(opts,files,role):
    capture={}
    meter=Meter(opts.port,opts.key)
    start=time.monotonic()
    execute(opts.manager,files,'cost','reader','local',SimpleNamespace(port=None,model=MODEL),
            role=role,infer=meter,capture=capture)
    capture['seconds']=round(time.monotonic()-start,3)
    patch=capture.pop('patch')
    require(capture['first'] and meter.calls,'no inference')
    capture.update(calls=meter.calls,patch_bytes=len(patch),patch_sha256=sha(patch),
                   duplicate_commands=len(meter.inspections)-len(set(meter.inspections)),
                   tool_result_bytes=sum(len(s.encode()) for s in meter.seen))
    return capture,patch

def totals(rows):
    calls=[c for r in rows for c in r['calls']]
    result=dict(requests=len(calls),tools=sum(r['tools'] for r in rows),
                seconds=round(sum(r['seconds'] for r in rows),3),
                duplicate_commands=sum(r['duplicate_commands'] for r in rows))
    for key in ('input','output','cached'):
        result[key]=sum(c[key] for c in calls) if all(c.get(key) is not None for c in calls) else None
    return result

def pilot(opts):
    previous,arms=study()
    docs=arms['baseline']
    # Small identical reading environment. No private data or other Actors' responses.
    files={k:docs[k] for k in (NOTE,LIB,RESTORE,ENGINE)}
    files['guide.md']=GUIDE
    report=dict(binary=sha(opts.manager.read_bytes()),model=MODEL,condition='explicit' if opts.explicit else 'original',developer={},arms={})
    with tempfile.TemporaryDirectory() as tmp:
        index,overhead=build_index(tmp,previous,docs)
    report['index']=overhead
    steward_role=STEWARD
    if opts.explicit:
        steward_role+=' Read knowledge/*.md and write their concrete observed outcomes into guide.md now. Call the bash tool to do this, not just describe a plan.'
    steward,patch=session(opts,files,steward_role)
    report['steward']=steward
    text=changed(patch,'guide.md',GUIDE)
    valid=bool(text and len(text.encode())<=2048 and steward['status']==0)
    steward['guide_used']=valid
    # An untrusted document only, not a prompt, shell input or executable patch.
    if valid: (opts.out/'guide.md').write_text(text)
    report['developer']={arm:[] for arm in ['baseline','index','model']}
    def save():
        (opts.out/'cost.json').write_text(json.dumps(report,indent=2)+'\n')
    save()
    print('steward',totals([steward]),'guide:',valid,flush=True)
    for i,(name,(topic,task,initial,expected)) in enumerate(PLAN.items()):
        hits=signals(previous,docs,[topic])
        order=['baseline','index','model']
        if i: order.reverse()
        first=None
        for arm in order:
            env=carry({**files,INTEREST:docs[INTEREST]},[topic],selected(hits,index if arm=='index' else {}))
            if arm=='model' and valid: env['guide.md']=text
            start=json.dumps(initial,indent=2)+'\n'
            env['expect.json']=start
            role=ROLE+' Repair the regression fixture in expect.json. '+task+' Use the local evidence. Modify only expect.json and keep its keys. No build is needed.'
            if opts.explicit:
                role+=' Call the bash tool now to read expect.json, guide.md and signals.md, and use bash to write the corrected file. Do not just describe a plan.'
            row,patch=session(opts,env,role)
            if first is None: first=row['first']
            require(row['first']==first,'unmatched developer input')
            row.update(task=name,verified=grade(patch,start,expected))
            report['developer'][arm].append(row)
            save()
            print(arm,name,totals([row]),'verified:',row['verified'],'status:',row['status'],flush=True)
    for arm,rows in report['developer'].items():
        full=totals(rows+([steward] if arm=='model' else []))
        if arm=='index': full['seconds']=round(full['seconds']+overhead['elapsed_ms']/1000,3)
        full['verified']=sum(r['verified'] for r in rows)
        full['developer']=totals(rows)
        full['tokens_per_verified']=round((full['input']+full['output'])/full['verified'],1) if full['verified'] and full['input'] is not None and full['output'] is not None else None
        report['arms'][arm]=full
    save()

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--explicit',action='store_true',help='separate condition with a concrete tool request')
    p.add_argument('--port',required=True,type=int,help='private local llama-server; never a forwarding gateway')
    p.add_argument('--key-file',type=Path,required=True)
    p.add_argument('--manager',type=Path,required=True)
    p.add_argument('--out',type=Path,required=True)
    opts=p.parse_args()
    opts.key=opts.key_file.read_text().strip()
    opts.manager=opts.manager.resolve()
    require(opts.key and 0<opts.port<65536,'invalid local connection')
    opts.out.mkdir(mode=0o700)
    pilot(opts)
