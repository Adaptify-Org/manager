"""Read only four fixed local benchmark archives. Print aggregates, never commands."""
from collections import Counter
from hashlib import sha256
from pathlib import Path
import json
import re

root = Path(__file__).resolve().parents[4] / 'benchmarks/results'
runs = ['20261218-103804-775415', '20261218-113041-932316', '20261218-140406-944707', '20261219-161733-514400']
# High-specificity screen, not proof: file contents and pasted logs may also match.
markers = re.compile(r'(?m)^fatal: |^Traceback \(most recent call last\):|^(?:/bin/bash|bash|/dev/fd/3): line \d+: .*(?:command not found|No such file or directory)')
total = Counter()
for tag in runs:
    group = root / (tag + '-smoke')
    seen = Counter()
    digest = sha256()
    for path in sorted(group.glob('*/agent/trajectory.json')):
        raw = path.read_bytes()
        digest.update(sha256(raw).digest())
        data = json.loads(raw)
        assert json.loads((path.parents[1] / 'result.json').read_bytes())['config']['agent']['kwargs']['mock'] is False
        seen['trials'] += 1
        prev = False
        for step in data['steps']:
            calls = {a['tool_call_id']: a for a in step.get('tool_calls', [])}
            assert len(calls) == len(step.get('tool_calls', []))
            seen['calls'] += len(calls)
            for obs in step.get('observation', {}).get('results', []):
                call = calls.pop(obs['source_call_id'])
                assert call['function_name'] == 'bash'
                args = call['arguments']
                status, _, text = obs['content'].partition('\n')
                seen['results'] += 1
                timed = status.startswith('timeout=') or status == 'command timed out'
                kind = 'timed' if timed else 'zero' if status == 'exit=0' else 'other'
                seen[kind] += 1
                if markers.search(text):
                    seen[kind + '_visible_marker'] += 1
                if not text.strip():
                    seen[kind + '_empty'] += 1
                if text.rstrip().endswith('[output truncated]'):
                    seen['bare_marker'] += 1
                if status == 'exit=-1':
                    seen['exit_minus_one'] += 1
                if 'timeout' in args and 'timeout_s' not in args:
                    seen['unrecognized_spelling'] += 1
                if timed:
                    if prev:
                        seen['adjacent_deadlines'] += 1
                    if status == 'command timed out':
                        seen['requested_deadline'] += 1
                    else:
                        limit = int(status.split('=')[1][:-1])
                        if args.get('timeout_s', 0) > limit:
                            seen['over_limit'] += 1
                        elif 'timeout' in args and 'timeout_s' not in args:
                            seen['wrong_field'] += 1
                            if args['timeout'] == limit:
                                seen['wrong_field_equal'] += 1
                        else:
                            seen['plain_host_deadline'] += 1
                prev = timed
            seen['unreturned'] += len(calls)
    print(tag, digest.hexdigest()[:16], seen['calls'], seen['results'], seen['timed'], seen['over_limit'], seen['wrong_field'])
    total.update(seen)
print(json.dumps(total, indent=2, sort_keys=True))
