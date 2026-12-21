"""Check the frozen pairs without inference or execution of Actor commands."""
from pathlib import Path
import hashlib
import json

here = Path(__file__).parent
rows = []
for case, (order, task) in json.loads((here / 'tasks.json').read_text()).items():
    for arm in order:
        row = json.loads((here / f'{case}-{arm}.json').read_text())
        assert row['name'] == case and row['arm'] == arm and row['check']
        assert row['taskSha'] == hashlib.sha256(task.encode()).hexdigest()
        assert row['subtype'] == 'success' and row['model'] == ['claude-opus-5-5']
        assert 1 <= len(row['calls']) <= 10
        if case != 'jobs':
            first = row['calls'][0]
            assert first['known'] == task.split('`')[1] and first['saved'] and first['different']
        terms = {
            'go': ['TestExclusiveCutoff', 'lease_test.go:94'],
            'diff': ['acct-0267', 'acct-0488', '64', '99', '72', '12'],
            'search': ['timeout-policies.conf', 'api083', '9127', '84', 'api144', '9853', '145'],
            'recovery': ['BATCH-5D31', 'lease'],
            'jobs': ['107', 'blue.csv', '137'],
        }
        assert all(t in row['answer'] for t in terms[case]), case
        rows.append(row)
assert len(rows) == 10
for arm in 'AB':
    group = [r for r in rows if r['arm'] == arm]
    print(arm, 'calls', sum(len(r['calls']) for r in group), 'input', sum(r['input'] for r in group),
          'output', sum(r['output'] for r in group), 'estimate', round(sum(r['usd'] for r in group), 7))
