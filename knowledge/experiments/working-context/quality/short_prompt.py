"""Regrade the shorter prompt against the frozen baseline. --live uses billed Luna calls."""
import argparse
import concurrent.futures
import json
from dataclasses import replace
from pathlib import Path
import tempfile

import run


def replay(root, label='short'):
    report=json.loads((root/'results.json').read_text())
    previous=json.loads((run.HERE/'record/results.json').read_text())
    assert report['tasks_sha']==previous['tasks_sha']==run.sha((run.HERE/'tasks.py').read_text())
    assert report['starter']==run.controls()==previous['starter']
    assert set(row['name'] for row in report['runs'])==set(run.TASKS)
    assert len(report['runs'])==len(run.TASKS)
    for r in report['runs']:
        name=r['name']
        task=run.TASKS[name]
        baseline=next(x for x in previous['runs'] if x['name']==name and x['arm']=='M')
        assert baseline['control_sha']==r['control_sha'] and baseline['prompt_sha']!=r['prompt_sha']
        with tempfile.TemporaryDirectory() as tmp:
            repo=Path(tmp)/'repo';run.init(repo,task)
            grade=run.score(task,repo,root/(name+'-M.patch'))
            for k,v in grade.items():assert r[k]==v,(name,k)
            if name=='overlay':
                extra=replace(task, private=('overlay({nil=>1},{nil=>nil})=={}','overlay({false=>{a:1}},{false=>{b:2}})=={false=>{a:1,b:2}}'))
                print('extra key cases:',run.grade((repo/'lib.rb').read_text(),extra)['hidden'])
        print(name,grade['scope'],grade['public'],sum(grade['hidden']),len(r['calls']),r['reported_public_pass'])
    for name,rows in [('previous',previous['runs']),(label,report['runs'])]:
        calls=[c for r in rows if r['arm']=='M' for c in r['calls']]
        totals={k:sum(c[k] for c in calls) for k in ('tools','input','cached','output')}
        print(name,len(calls),totals,'uncached',totals['input']-totals['cached'])


def collect(out):
    baseline=run.controls()
    print('All starter and reference controls passed.',flush=True)
    result={'model':run.MODEL,'tasks_sha':run.sha((run.HERE/'tasks.py').read_text()),'starter':baseline,'runs':[]}
    with concurrent.futures.ThreadPoolExecutor(2) as pool:
        futures=[pool.submit(run.execute,name,'M','',out) for name in run.TASKS]
        for f in concurrent.futures.as_completed(futures):
            result['runs'].append(f.result())
            (out/'results.json').write_text(json.dumps(result,indent=2,ensure_ascii=False)+'\n')

if __name__=='__main__':
    ap=argparse.ArgumentParser(description=__doc__);ap.add_argument('out',type=Path);ap.add_argument('--live',action='store_true');args=ap.parse_args()
    out=args.out.resolve()
    if args.live:
        out.mkdir(exist_ok=True)
        if (out/'results.json').exists():raise SystemExit('choose an empty directory')
        collect(out)
    replay(out)
