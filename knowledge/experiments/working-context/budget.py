"""Offline source coverage, not model quality. Only synthetic benchmark logs."""
import json
from pathlib import Path
from statistics import median

ROOT = Path(__file__).resolve().parents[3] / 'benchmarks/results'
RUNS = ('23177956', 'ad609ccf')
TASKS = ('evolve', 'handoff', 'noise', 'recall')


def cost(group):
    # Count message wrappers, call arguments and results; omit constant system/tools.
    return sum((len(json.dumps(m, ensure_ascii=False, separators=(',', ':'))) + 3) // 4
               for m in group)


def samples():
    for run in RUNS:
        for task in TASKS:
            path = ROOT / ('context-claude-' + run) / 'base' / task / 'requests.jsonl'
            rows = [json.loads(line)['messages'] for line in path.read_text().splitlines()]
            source = rows[0][-1]
            assert source['role'] == 'user'
            # Stop before any answer/search generated in response to the correction.
            visible = next(r for r in rows[1:] if r[-1]['role'] == 'user'
                           and not r[-1]['content'].startswith('[harness]'))
            previous = next(m for m in reversed(visible[:-1])
                            if m['role'] == 'assistant' and not m.get('tool_calls'))
            groups = []
            for m in visible[:-1]:
                if m['role'] == 'system':
                    continue
                if m['role'] == 'tool':
                    assert m['tool_call_id'] in [t['id'] for t in groups[-1][0]['tool_calls']]
                    groups[-1].append(m)
                else:
                    groups.append([m])
            yield task, source, previous, groups, visible[-1]


def pick(budget, policy, source, groups, current):
    # Simulate one exact record fetch if the original is no longer visible.
    # The source ID is assumed known. Count fetched content, not lookup latency.
    kept = [current]
    if policy != 'recent' and cost([source, current]) <= budget:
        kept.append(source)
    # A third policy carries just the explicit summary from long observations.
    # Keep it as a sourced excerpt, not a forged tool response or an instruction.
    if policy == 'excerpt':
        for index, group in enumerate(groups):
            for m in group:
                if m['role'] != 'tool' or len(m['content']) < 2048:
                    continue
                for line in m['content'].splitlines():
                    if line.startswith('summary:'):
                        excerpt = {'role': 'excerpt', 'source': index, 'content': line}
                        if cost(kept + [excerpt]) <= budget:
                            kept.append(excerpt)
    for group in reversed(groups):
        if group == [source] and source in kept:
            continue
        if cost(kept) + cost(group) > budget:
            break
        kept.extend(group)
    assert current in kept and cost(kept) <= budget
    return kept


def main():
    data = list(samples())
    print('cap policy    original+correction  +last reply  diagnostic  median used')
    for budget in (128, 256, 512, 1024, 2048, 4096, 8192):
        for policy in ('recent', 'source', 'excerpt'):
            both = complete = diagnostic = 0
            used = []
            for task, source, previous, groups, current in data:
                kept = pick(budget, policy, source, groups, current)
                both += source in kept
                complete += source in kept and previous in kept
                if task == 'noise':
                    diagnostic += any(m['role'] in ('tool', 'excerpt') and 'summary: valid tickets' in m['content'] for m in kept)
                used.append(cost(kept))
            print(f'{budget:4} {policy:8}  {both}/8                  {complete}/8          {diagnostic}/2          {median(used):g}')


if __name__ == '__main__':
    main()
