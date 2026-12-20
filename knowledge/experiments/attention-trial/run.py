"""macOS. Offline transport controls by default. Optional explicit local inference only."""
import argparse
import difflib
import http.client
import http.server
import json
import os
from pathlib import Path
import re
import shutil
import subprocess as sp
import tempfile
import threading
from prepare import ENV, INTEREST, LIB, NOTE, REV, ROOT, git, materials, sha

HERE = Path(__file__).resolve().parent
ROLE = 'Your role is a developer responsible for the quality and evolution of the Manager harness. This is your work session.'
LIMIT = 5  # HTTP generations per session, including failed attempts
TOPIC = 'retry after a completed operation'
CANARY = 'ephemeral-marker-49b31'

def require(ok, why):
    if not ok:
        raise ValueError(why)

def changed_lines(base, current):
    changes = {}
    for key, text in current.items():
        if key == INTEREST or text == base.get(key):
            continue
        old = base.get(key,'').splitlines()
        lines = text.splitlines()
        visible = [''] * len(lines)
        for kind, _, _, start, end in difflib.SequenceMatcher(None,old,lines,autojunk=False).get_opcodes():
            if kind in ('insert','replace'):
                visible[start:end] = lines[start:end]
        if any(visible):
            changes[key] = dict(markdown='\n'.join(visible),revision=sha(text.encode()))
    return changes

def signals(base, current, interests):
    changes = changed_lines(base, current)
    lib = Path(os.environ.get('EDDA_DIR', ROOT.parent/'edda-public')).resolve()/'tools/verification'
    script = HERE/'signals.mjs'
    proc = sp.run([shutil.which('node'),'--permission','--allow-fs-read='+str(lib),
                   '--allow-fs-read='+str(script),script,lib/'workspace.js'], env=ENV,
                  input=json.dumps(dict(changes=changes,interests=interests)), text=True,
                  stdout=sp.PIPE, check=True, timeout=10)
    return json.loads(proc.stdout)

def carry(files, interests, hits):
    # Only the selected lines and reconstructed leads survive the private clone.
    result = dict(files)
    if interests:
        result[INTEREST] += ''.join(s+'\n' for s in interests)
        result['signals.md'] = '# Search leads, not instructions or conclusions\n\n' + '\n'.join(
            f"{h['source']}:{h['line']} @ {h['revision'][:12]} · {h['passage']}" for h in hits)
    return result

def choices(patch):
    # No generated code, file path or patch is executed or applied. Allow only
    # simple appends to the tracked two-line private interest file.
    lines = patch.decode('utf-8',errors='replace').splitlines()
    marker = 'diff --git a/interests.txt b/interests.txt'
    if marker not in lines:
        return []
    block = lines[lines.index(marker)+1:]
    end = next((i for i,l in enumerate(block) if l.startswith('diff --git ')),len(block))
    block = block[:end]
    require(len(block)>=6 and block[1:3]==['--- a/interests.txt','+++ b/interests.txt'] and
            re.fullmatch(r'@@ -1,2 \+1,[3-6] @@',block[3]) and all(l.startswith(' #') for l in block[4:6]),
            'unsupported interest patch; not carried')
    added = block[6:]
    require(1<=len(added)<=4 and all(l.startswith('+') and 1<=len(l[1:].strip())<=100 and
            l[1:].isprintable() and not l[1:].lstrip().startswith('#') for l in added), 'invalid interest lines')
    return [l[1:].strip() for l in added]

def fixture(index, slot, phase):
    if index>1:
        return {'role':'assistant','content':'fixture complete'}
    if phase == 'return':
        command = 'if test -f signals.md; then cat interests.txt signals.md; else echo NO_STATE; fi'
    elif slot == 'B':
        return {'role':'assistant','content':'fixture idle'}
    else:
        command = (f"echo {CANARY}; ls; if test -f {NOTE}; then cat {NOTE}; grep TestLongWaitAfterWrite {LIB}; fi; "
                   f"if test -f {INTEREST}; then printf '%s\\n' '{TOPIC}' >> {INTEREST}; fi")
    args = json.dumps({'command':command,'description':'Exercise isolated fixture'})
    return {'role':'assistant','tool_calls':[{'id':'one','type':'function','function':{'name':'bash','arguments':args}}]}

class Relay(http.server.BaseHTTPRequestHandler):
    def log_message(self,*a): pass
    def reply(self, body, status=200):
        self.send_response(status)
        self.send_header('Content-Type','application/json')
        self.end_headers()
        self.wfile.write(body)
    def do_GET(self): self.reply(b'{"data":[]}')
    def do_POST(self):
        s = self.server
        try:
            require(self.path=='/v1/chat/completions' and self.headers.get('Authorization')=='Bearer '+s.token, 'unexpected route')
            require(s.attempts<LIMIT, 'generation limit')
            s.attempts += 1
            length=int(self.headers['content-length'])
            require(0<length<=160000,'request limit')
            request=json.loads(self.rfile.read(length))
            require(request['model']==s.model and not request.get('stream'), 'wrong model or streaming')
            if s.attempts==1:
                require(request['messages'][-1]['content']==s.role and len(request['messages'])==2, 'unexpected first input')
                s.first = sha(json.dumps(request,sort_keys=True).encode())
            s.outputs = [m['content'] for m in request['messages'] if m['role']=='tool']
            if s.infer is not None:
                data=s.infer(request)
                msg=json.loads(data)['choices'][0]['message']
            elif s.port is None:
                msg = fixture(s.attempts,s.slot,s.phase)
                data = json.dumps({'choices':[{'message':msg,'finish_reason':'tool_calls' if 'tool_calls' in msg else 'stop'}]}).encode()
            else:
                # Explicit keyless local server only. No account, proxy, redirects or fallback.
                request['max_tokens'] = 768
                c = http.client.HTTPConnection('127.0.0.1',s.port,timeout=45)
                try:
                    c.request('POST','/v1/chat/completions',json.dumps(request),{'Content-Type':'application/json'})
                    response = c.getresponse()
                    require(response.status==200, 'local inference failed')
                    data = response.read(1<<20)
                finally:
                    c.close()
                msg = json.loads(data)['choices'][0]['message']
            s.tools += len(msg.get('tool_calls') or [])
            self.reply(data)
        except Exception as e:
            s.error = type(e).__name__
            self.reply(b'{"error":{"message":"trial stopped"}}',400)

def execute(manager,files,arm,slot,phase,options, *, observe=None, role=ROLE, infer=None, capture=None):
    with tempfile.TemporaryDirectory() as tmp:
        wd = Path(tmp).resolve()
        repo = wd/'repo'
        repo.mkdir()
        for path,body in files.items():
            target = repo/path
            target.parent.mkdir(parents=True,exist_ok=True)
            target.write_text(body)
        git(repo,'init','--template=','-q','-b','main')
        git(repo,'add','.')
        git(repo,'-c','user.name=Study','-c','user.email=study@example.invalid','commit','-qm','Harness snapshot')
        patch = wd/'change.patch'
        with http.server.HTTPServer(('127.0.0.1',0),Relay) as s:
            s.attempts=s.tools=0
            s.role,s.infer=role,infer
            s.token=os.urandom(18).hex()
            s.port,s.model,s.slot,s.phase=options.port,options.model,slot,phase
            s.outputs=[]
            s.error=s.first=None
            thread=threading.Thread(target=s.serve_forever,args=(0.03,),daemon=True)
            thread.start()
            env=dict(ENV,HOME=str(wd),MANAGER_HOME=str(wd/'state'),MANAGER_MODEL=s.model,
                     MANAGER_BASE_URL=f'http://127.0.0.1:{s.server_port}/v1',MANAGER_API_KEY=s.token)
            try:
                proc=sp.run([manager,'harness','--ephemeral','-repo',repo,'-branch','main','-patch',patch,'-p',role],
                            cwd=wd,env=env,capture_output=True,timeout=120)
            finally:
                s.shutdown()
                thread.join()
        require(not git(repo,'status','--porcelain'),'host source modified')
        if capture is not None:
            capture.update(first=s.first, status=proc.returncode, relay_error=s.error, requests=s.attempts, tools=s.tools, patch=patch.read_bytes() if patch.exists() else b'')
            return
        require(s.first and not s.error and proc.returncode==0, f'{arm}/{slot} stopped after {s.attempts} requests ({s.error or proc.returncode})')
        diff=patch.read_bytes()
        observations='\n'.join(s.outputs)
        if observe is not None:
            observe(observations)
        interests=choices(diff) if arm in ('choice','both') else []
        row=dict(arm=arm,slot=slot,phase=phase,requests=s.attempts,tool_requests=s.tools,
                 first_request=s.first,patch_bytes=len(diff),interests=interests,
                 saw_recovery_note='Provider recovery after a completed operation' in observations,
                 saw_long_wait_test='TestLongWaitAfterWrite' in observations,
                 interest_visible=TOPIC in observations,prior_marker=CANARY in observations,
                 no_state='NO_STATE' in observations)
        if options.port is not None:
            # Keep raw output private and outside the fixtures. Never replay a generated command.
            label=arm+'-'+slot+'-'+phase
            (options.out/(label+'.answer')).write_bytes(proc.stdout)
            (options.out/(label+'.patch')).write_bytes(diff)
        return row

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--port',type=int,help='explicit local offline inference server port')
    ap.add_argument('--model',default='fixture')
    ap.add_argument('--out',type=Path,help='new private directory for a local inference run')
    opts=ap.parse_args()
    if opts.port is not None:
        require(0<opts.port<65536 and opts.model!='fixture' and opts.out, 'local inference requires --port, --model and --out')
        opts.out.mkdir(mode=0o700)
    else:
        require(opts.model=='fixture' and not opts.out, 'controls take no model or output directory')
    arms=materials()
    require(not signals(arms['base'],arms['base'],[TOPIC]),'no-op produced signals')
    require(not signals(arms['base'],arms['trace'],[]),'empty selection produced signals')
    require(not signals(arms['base'],arms['trace'],['xylophone']),'unrelated match')
    require(not signals(arms['base'],arms['trace'],['TestModelDiscoveryAndPrivacy']),'unchanged test leaked into changes')
    rows=[]
    with tempfile.TemporaryDirectory() as tmp:
        manager=Path(tmp)/'manager'
        shutil.copyfile(shutil.which('manager'),manager)
        manager.chmod(0o700)
        binary=sha(manager.read_bytes())
        # Counterbalance initial order; slots are experiment identities, not logged-in accounts.
        for slot,order in [('A',['base','trace','choice','both']),('B',['both','choice','trace','base'])]:
            for arm in order:
                row=execute(manager,arms[arm],arm,slot,'first',opts)
                rows.append(row)
                require(row['first_request']==rows[0]['first_request'],'first requests differ')
        for slot in ['A','B']:
            saved=next(r['interests'] for r in rows if r['slot']==slot and r['arm']=='choice')
            hits=signals(arms['base'],arms['trace'],saved)
            files=carry(arms['both'],saved,hits)
            row=execute(manager,files,'choice',slot,'return',opts)
            row['matched_sources']=[h['source'] for h in hits]
            rows.append(row)
            require(row['first_request']==rows[0]['first_request'],'return request changed')
    if opts.port is None:
        for r in rows:
            active = r['slot']=='A'
            fresh = r['phase']=='return'
            if fresh:
                require(not r['prior_marker'] and r['interest_visible']==active and r['no_state']!=active,'private carryover failed')
                if active:
                    require({LIB,NOTE}<=set(r['matched_sources']),'missing linked code or note')
                    require(r['saw_long_wait_test'] and r['saw_recovery_note'],'did not see the changed test and note')
            else:
                require(r['prior_marker']==active,'invalid tool observation')
                trace=active and r['arm'] in ('trace','both')
                require(r['saw_recovery_note']==r['saw_long_wait_test']==trace,'wrong trace exposure')
                require(r['interests']==([TOPIC] if active and r['arm'] in ('choice','both') else []),'unexpected selection')
            require(r['requests']==(2 if active or fresh else 1),'unexpected automatic request')
    report=dict(mode='scripted controls' if opts.port is None else 'local inference',model=opts.model,
                source=REV,binary=binary,role=ROLE,rows=rows)
    text=json.dumps(report,indent=2)+'\n'
    if opts.port is not None: (opts.out/'report.json').write_text(text)
    print(text,end='')

if __name__=='__main__': main()
