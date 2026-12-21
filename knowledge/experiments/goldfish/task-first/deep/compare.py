"""Board and recovery probes on the real Manager runtime. Replacements exist only in the Go compiler view."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

STUDY = Path(__file__).resolve().parent
ROOT = STUDY.parents[4]
BOARD = ROOT / 'internal' / 'board'


def replace_once(text, old, new):
    if text.count(old) != 1:
        raise ValueError('Working tree changed; review the experiment before applying: ' + old)
    return text.replace(old, new)


def overlay(directory, include_intent):
    # Deliberately narrow hypothesis: current holder opens a question for the held goal.
    # Do NOT infer old links on read; a reply belongs to its question, not the replier's goal.
    needs = (BOARD / 'needs.go').read_text()
    needs = replace_once(needs, '\tm.GoalID = ""\n', '')
    needs = replace_once(needs, '\t\tcount := 0\n\t\tfor _, n := range s.Needs {', '''\t\tif m.GoalID != "" {
            g := s.goal(m.GoalID)
            if g == nil || !covers(m.Scope, g.Scope) { return Mark{}, errors.New("invalid_scope") }
            m.Scope = g.Scope
        }
        count := 0
        for _, n := range s.Needs {''')
    needs = replace_once(needs, 'if n.To == m.To &&', 'if n.GoalID == m.GoalID && n.To == m.To &&')
    needs = replace_once(needs, 'm.Scope, m.NeedID = question.Scope, id',
                         'm.Scope, m.NeedID, m.GoalID = question.Scope, id, question.GoalID')
    goals = (BOARD / 'goals.go').read_text()
    goals = replace_once(goals, 'if g.State != "done" ||',
                         'if g.State != "done" || slices.ContainsFunc(s.Needs, func(n Mark) bool { return n.GoalID == target }) ||')
    mapping = {}
    for name, body in [('needs.go', needs), ('goals.go', goals)]:
        path = directory / name
        path.write_text(body)
        mapping[str(BOARD / name)] = str(path)
    if include_intent:
        # Current goals cannot be edited in place. If that changes, use the
        # admitted version, never look up the latest text as this probe does.
        original = ROOT / 'runtime' / 'board.go'
        path = directory / 'thread.go'
        anchor = 'thread.Needs = append(thread.Needs, n)'
        projection = anchor + """
                        if n.Kind == "need" && n.GoalID != "" {
                            for _, g := range view.Goals {
                                if g.GoalID == n.GoalID && g.Scope == n.Scope {
                                    thread.Goals = []board.Goal{{Mark: board.Mark{
                                        Kind: "goal", GoalID: g.GoalID, Scope: g.Scope, Text: g.Text,
                                        Actor: g.Actor, At: g.At,
                                    }, State: g.State}}
                                    break
                                }
                            }
                        }"""
        path.write_text(replace_once(original.read_text(), anchor, projection))
        mapping[str(original)] = str(path)
    return config_for(directory, mapping)


def recovery(directory):
    # Compare independently of the question changes. Normal client close
    # already checks exact reciprocal pins before finishing the process.
    mapping = {}
    for name, count in [('process.go', 1), ('plan.go', 2)]:
        original = ROOT / 'runtime' / name
        path = directory / name
        text = original.read_text()
        end = 'p.finish("exited")'
        if text.count(end) != count or 'r.stopExchange(p)' in text:
            raise ValueError('Recovery changed; review the comparison: ' + name)
        path.write_text(text.replace(end, 'r.stopExchange(p)\n' + end))
        mapping[str(original)] = str(path)
    return config_for(directory, mapping)


def config_for(directory, mapping):
    subprocess.run(['gofmt', '-w', *mapping.values()], check=True)
    config = directory / 'overlay.json'
    config.write_text(json.dumps({'Replace': mapping}))
    return str(config)


def run(label, variant=None, intent=False, cleanup=False):
    print('----', label, '----', flush=True)
    args = ['go', 'test', '-p', '2', '-tags=workstudy', '-count=1', '-v']
    if variant:
        args += ['-overlay', variant]
    if cleanup:
        args += ['-run', '^TestInterruptedBoardTurn$']
    else:
        args += ['./internal/board']
    args += ['./' + str(STUDY.relative_to(ROOT))]
    env = {k: v for k, v in os.environ.items() if not k.startswith('LAZY_WORK_')}
    env.update(LAZY_WORK_EXPECT_LINK=str(int(bool(variant) and not cleanup)),
               LAZY_WORK_EXPECT_INTENT=str(int(intent)), LAZY_WORK_EXPECT_CLEAN=str(int(cleanup)))
    subprocess.run(args, cwd=ROOT, check=True, env=env)


if __name__ == '__main__':
    run('current checkout')
    for intent, label in [(False, 'goal ID'), (True, 'goal ID and selected intent')]:
        with tempfile.TemporaryDirectory(prefix='board-comparison-') as tmp:
            run(label + ' (temporary overlay)', overlay(Path(tmp), intent), intent)
    with tempfile.TemporaryDirectory(prefix='pair-comparison-') as tmp:
        run('paired recovery only (temporary overlay)', recovery(Path(tmp)), cleanup=True)
