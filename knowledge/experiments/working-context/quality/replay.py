"""Regrade the saved patches in a macOS sandbox; no model, keys or network required."""
import collections
import json
from pathlib import Path
import sys
import tempfile

from run import HERE, TASKS, controls, init, score, sha


def replay(root):
    report = json.loads((root / 'results.json').read_text())
    assert report['tasks_sha'] == sha((HERE / 'tasks.py').read_text())
    assert controls() == report['starter']
    pairs = collections.defaultdict(dict)
    totals = {arm: collections.Counter() for arm in 'MF'}
    for r in report['runs']:
        name, arm = r['name'], r['arm']
        assert name in TASKS and arm in totals and arm not in pairs[name]
        pairs[name][arm] = r
        patch = root / (name + '-' + arm + '.patch')
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp) / 'fixture'
            init(repo, TASKS[name])
            grades = score(TASKS[name], repo, patch)
        for k, result in grades.items():
            assert r[k] == result, (name, arm, k)
        correct = grades['scope'] and grades['public'] and all(grades['hidden'])
        assert r['solved'] == (r['status'] == 0 and correct)
        t = totals[arm]
        t.update(tasks=1, solved=int(r['solved']), hidden=sum(grades['hidden']),
                 public=int(grades['public']), calls=len(r['calls']),
                 pass_seen=int(r['reported_public_pass']))
        for item in r['calls']:
            for k in ('tools', 'input', 'cached', 'output'):
                assert isinstance(item[k], int) and item[k] >= 0
                t[k] += item[k]
            t['uncached'] += item['input'] - item['cached']
    for name,pair in pairs.items():
        assert set(pair) == set(totals)
        m, f = pair['M'], pair['F']
        assert m['control_sha'] == f['control_sha']
        assert m['prompt_sha'] != f['prompt_sha']
        print(name, [(r['arm'],r['solved'],sum(r['hidden']),len(r['calls'])) for r in (m,f)])
    for arm,t in totals.items():
        print(arm, dict(t))
    if len(pairs) < len(TASKS):
        print('INCOMPLETE:', len(pairs), 'of', len(TASKS), 'pairs')


if __name__ == '__main__':
    replay(Path(sys.argv[1]).resolve() if len(sys.argv)>1 else HERE/'record')
