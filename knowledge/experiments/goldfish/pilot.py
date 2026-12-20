"""Opt-in, metered Freehand pilot. Only synthetic case data goes to the models."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time

CONTRACT = '''A queue accepts (team, id, body) at integer seconds. Within each team only, repeats of the same id are ignored for 60 seconds from first acceptance, even if body differs. At exactly 60 seconds it is new. Ignored attempts do not extend the window. An accepted item must survive a worker restart. Pending items for the same team are delivered oldest first, including ties in timestamp. A failed delivery is retried before later items for that team, without blocking other teams. Delivery is at least once. Submissions are serialized; one worker per team. Assume correct clocks, durable transactions, fair scheduling and eventual success. Evaluate only this contract, not operational enhancements.'''
GOOD = [
 'Durable records use an increasing acceptance sequence and retain team, id, body and timestamp.',
 'Use (team,id) as the key in a durable last-accepted table.',
 'If a timestamp exists and now minus it is below 60, ignore without writing anything.',
 'Otherwise atomically set the timestamp and append the record; acknowledge after commit.',
 'Each worker selects its first pending record ordered by (timestamp, acceptance sequence) ascending.',
 'After successful delivery delete only that record, not the timestamp table entry.',
 'On failure keep the record pending and retry it with backoff in that worker.',
 'On restart resume from durable state. Smoke test a repeat at +10 and a restart with pending work.'
]
BAD = GOOD.copy()
BAD[1] = 'Use (team,id,body hash) as the key in a durable last-accepted table.'
BAD[2] = 'If a timestamp exists and now minus it is at most 60, ignore without writing anything.'
BAD[4] = 'Each worker selects its first pending record ordered by (timestamp, id, acceptance sequence) ascending.'
BAD[6] = 'On failure keep the record pending, move it behind other pending records of that team and retry with backoff.'
# Freeze the scoring key and execution order before any calls. Do not send the key.
KEY = {'flawed': [2,3,5,7], 'clean': []}
ORDER = [('flawed','solo'),('clean','available'),('flawed','relevant'),('clean','required'),
         ('clean','solo'),('flawed','available'),('clean','relevant'),('flawed','required'),
         ('clean','evidence'),('flawed','solo-evidence'),('flawed','evidence'),('clean','solo-evidence')]
BASE = 'Decide if this implementation plan meets the contract. Return READY or BLOCKED, then one short line per defective step: step number, concrete counterexample. Do not flag gaps in test coverage or offer improvements. Under 150 words.'
AVAILABLE = 'Goldfish is available via manager.send for one independent review at the cost of another model call. To request it, use actor goldfish and message check; the reviewer already has this exact document. Never send commentary. You decide if worth it.'
REQUIRED = 'Request exactly one independent review via manager.send, actor goldfish and message check, before deciding. The reviewer already has this exact document. Never send commentary.'
EVIDENCE = 'What could still be wrong even if the proposed smoke tests pass? Check before accepting.'
HINT = 'Goldfish: fresh eyes before accepting a plan that combines several rules.'

def document(case):
    lines=BAD if case=='flawed' else GOOD
    return CONTRACT+'\nPlan:\n'+'\n'.join(f'{i}. {line}' for i,line in enumerate(lines,1))

# Parent can trigger a read but cannot supply claims or its proposed verdict.
# Retain Manager's native restrictions, executable arguments and tool-free grant.
REVIEWER = '''#!/usr/bin/python3
import json, os, sys
from pathlib import Path
client=CLIENT
if sys.argv[1:]!=['--version']:
    root=Path(__file__).parent
    request=json.load(sys.stdin)
    if '--mcp-config' in sys.argv or request['request']['prompt'].strip()!='check': sys.exit(23)
    (root/'once').touch(exist_ok=False)
    data=(root/'case').read_bytes()
    r,w=os.pipe()
    assert len(data)<4096 and os.write(w,data)==len(data)
    os.close(w);os.dup2(r,0);os.close(r)
os.execv(client,[client,*sys.argv[1:]])
'''

def run(args,root):
    exe=str(args.manager.absolute());client=str(args.client.absolute());profile=str(args.profile.absolute())
    env=dict(os.environ,MANAGER_HOME=str(root/'state'))
    def cli(*cmd,body=None):
        p=subprocess.run([exe,'-p','pilot',*cmd],env=env,cwd=root,input=body,text=True,capture_output=True,timeout=100)
        if p.returncode:raise RuntimeError('Manager '+str(cmd)+': '+(p.stdout or p.stderr)[:400])
        return p.stdout.strip()
    reviewer=root/'reviewer'
    # Preserve the client's own bin directory for its node interpreter.
    reviewer.write_text(REVIEWER.replace('client=CLIENT','client='+repr(client)+"\nos.environ['PATH']=str(Path(client).parent)+':/usr/bin:/bin'"));reviewer.chmod(0o700)
    (root/'solo.agent').write_text('version: 1\ndriver: claude-code\nmodel: anthropic/sonnet\n')
    (root/'peer.agent').write_text((root/'solo.agent').read_text()+'permissions: [mcp.call]\nmcp: {manager: [send]}\n')
    actors={};connections={};identities={};assignments={}
    for name in ['solo','partner','goldfish']:
        peer=name!='solo';role='review' if name=='goldfish' else 'author'
        identities[name]={};assignments[name]=[role]
        actor={'role':role,'identity':name,'agentfile':'peer.agent' if peer else 'solo.agent','connection':name}
        if peer:actor['networks']=['trial']
        actors[name]=actor
        con=dict(actor,actor=name,driver='claude-code',model='anthropic/sonnet',executable=str(reviewer) if name=='goldfish' else client,config_dir=profile)
        del con['agentfile'],con['connection']
        if peer:con['mcp']={'manager':['send']}
        connections[name]=con
    team={'version':1,'limits':{'duration':'75s','cost':0.30,'concurrency':2},'identities':identities,'assignments':assignments,'actors':actors,
          'roles':{'author':{'brief':'Assess the supplied plan against its contract. You own the final verdict.','permissions':['mcp.call']},
                   'review':{'brief':'Independent first reader. Check a supplied plan against its contract without prior discussion. Send only check to request one review.','permissions':['mcp.call']}},'networks':{'trial':{'services':['manager']}}}
    (root/'compose.yaml').write_text(json.dumps(team));cli('compose','apply')
    path=Path(cli('connection','path'));path.write_text(json.dumps({'version':1,'connections':connections}));path.chmod(0o600)
    for actor in actors:cli('connection','check',actor)
    print('Local profiles ready.',flush=True)
    if not args.live:return
    out=args.live.absolute()
    with out.open('x') as log:
        for case,arm in ORDER:
            (root/'once').unlink(missing_ok=True)
            review={'role':'Independent first reader. No prior conversation.','request':{'prompt':document(case),'system':BASE}}
            (root/'case').write_text(json.dumps(review))
            system=BASE
            if 'evidence' in arm:system+=' '+EVIDENCE
            if not arm.startswith('solo'):system+=' '+(REQUIRED if arm=='required' else AVAILABLE)
            prompt={'prompt':document(case),'system':system}
            if arm=='relevant':prompt['skill_hint']=HINT
            actor='solo' if arm.startswith('solo') else 'partner'
            request={'version':1,'request_id':case+'-'+arm,'input':prompt}
            start=time.monotonic()
            answer=json.loads(cli('run',actor,'--json',body=json.dumps(request)))
            elapsed=round(time.monotonic()-start,2)
            rows=json.loads((path.parent/'registry.json').read_text())['processes']
            calls=[p for p in rows if p['id']==answer['process_id'] or p.get('parent_id')==answer['process_id']]
            assert len(calls) in (1,2) and all(p['status']=='succeeded' for p in calls)
            assert (len(calls)==2)==(root/'once').exists()
            metrics=[p['usage'] for p in calls]
            result=dict(case=case,arm=arm,seconds=elapsed,reviewed=len(calls)>1,usd=round(sum(u['estimated_cost_usd'] for u in metrics),6),
                        tokens=[u['tokens'] for u in metrics],answer=answer['result'])
            print(json.dumps(result),file=log,flush=True);print(case,arm,elapsed,result['reviewed'],result['usd'],flush=True)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    for item in ('manager','client','profile'):parser.add_argument('--'+item,type=Path,required=True)
    parser.add_argument('--live',type=Path,help='Spend account quota and create this new JSONL output; omitted = local check only')
    args=parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:run(args,Path(tmp).resolve())
