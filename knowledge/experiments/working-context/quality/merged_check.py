"""Offline audit by default; --live-advice makes two billed Luna trials in private copies."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil

import judgment
import run
import short_prompt


def advice(out):
    exe = Path(shutil.which('manager'))
    results = {'model': run.MODEL, 'prompt': judgment.PROMPT,
               'binary': hashlib.sha256(exe.read_bytes()).hexdigest(), 'runs': []}
    target = out/'judgment.json'
    if target.exists():
        raise SystemExit('Choose a directory without a previous judgment result')
    for case in judgment.CASES:
        row = judgment.trial(exe, case, 'merged')
        results['runs'].append(row)
        target.write_text(json.dumps(results, indent=2, ensure_ascii=False)+'\n')
        print(case, row['saw_config'], row['saw_incident'], row['patch_bytes'], row['final'], flush=True)


def audit(out):
    short_prompt.replay(out, label='merged')
    previous = json.loads((run.HERE/'short'/'judgment.json').read_text())
    current = json.loads((out/'judgment.json').read_text())
    assert previous['model'] == current['model'] == run.MODEL
    assert previous['prompt'] == current['prompt'] == judgment.PROMPT
    assert {r['case'] for r in current['runs']} == set(judgment.CASES)
    assert len({r['control_sha'] for r in previous['runs']+current['runs']}) == 1
    assert len({r['prompt_sha'] for r in previous['runs']+current['runs']}) == 3
    for r in current['runs']:
        print(r['case'], 'config', r['saw_config'], 'incident', r['saw_incident'], 'changes', r['patch_bytes'])
    baseline = json.loads((run.HERE/'record'/'results.json').read_text())
    short = json.loads((run.HERE/'short'/'results.json').read_text())
    new = json.loads((out/'results.json').read_text())
    assert len({r['prompt_sha'] for r in current['runs']+new['runs']}) == 1
    for task in run.TASKS:
        rows = [next(r for r in report['runs'] if r['name']==task and r['arm']=='M')
                for report in (baseline,short,new)]
        assert len({r['control_sha'] for r in rows})==1
        print(task, 'hidden passes (old, short, merged)', [sum(r['hidden']) for r in rows])


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out', type=Path, default=run.HERE/'merged', nargs='?')
    parser.add_argument('--live-advice', action='store_true')
    args = parser.parse_args()
    if args.live_advice:
        advice(args.out.resolve())
    else:
        audit(args.out.resolve())
