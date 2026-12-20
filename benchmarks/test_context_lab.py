import json
import unittest

from context_lab.actor import parse_decision


class DecisionTests(unittest.TestCase):
    def test_single_decision(self):
        for obj in [
            {"tool": "bash", "arguments": {"command": "echo hello"}, "progress": "Checking"},
            {"answer": "hello"},
            {"tool": "history", "arguments": {}},
        ]:
            for body in [json.dumps(obj), "```json\n" + json.dumps(obj) + "\n```"]:
                self.assertEqual(parse_decision(body, ["bash", "history"]), obj)

    def test_ambiguous_decisions_are_not_commands(self):
        one = '{"tool":"bash","arguments":{"command":"true"}}'
        for body in [
            "I'll check.\n\n" + one,
            "<invoke:bash\n" + one,
            one + one,
            one + " done",
            "```json\n" + one,
            one[:-1] + ',"answer":"stop"}',
            '{"tool":"bash","arguments":{"command":"a","command":"b"}}',
            '{"tool":"bash","arguments":{"timeout_s":NaN}}',
            '{"tool":"history","arguments":{}}',
            '{"answer":"stop","tool":"bash"}',
            '{"tool":"bash","progress":false,"arguments":{}}',
            "[]",
            "null",
            None,
        ]:
            with self.subTest(body=body), self.assertRaises((ValueError, TypeError)):
                parse_decision(body, ["bash", "context"])


class PairAuditTests(unittest.TestCase):
    def test_require_matched_build_and_pair(self):
        from context_compare import matched

        plan = {
            "stage": "context-lab",
            "paired_id": "p",
            "tasks": ["recall"],
            "arms": {"base": "a", "unified": "b"},
            "rounds": 2,
            "round": 1,
        }
        other = dict(plan, round=2)
        matched(plan, other)
        for broken in [
            plan,
            dict(other, paired_id="z"),
            dict(other, tasks=["observe"]),
            dict(other, arms={"base": "c", "unified": "b"}),
        ]:
            with self.assertRaises(ValueError):
                matched(plan, broken)

    def test_failures_count_and_unknown_usage_is_not_free(self):
        from context_compare import summarize

        row = {
            "passed": True,
            "malformed": False,
            "seconds": 4.0,
            "calls": 4,
            "prompt_tokens": 200,
            "list_usd": 0.1,
        }
        summary = summarize([row, dict(row, passed=False, malformed=True, prompt_tokens=None)])
        self.assertEqual((summary["passed"], summary["trials"], summary["malformed"]), (1, 2, 1))
        self.assertEqual(summary["calls"], 8)
        self.assertIsNone(summary["input"])
        self.assertAlmostEqual(summary["list_usd"], 0.2)

    def test_missing_decision_and_malformed_pass_rejected(self):
        import tempfile
        from pathlib import Path

        from context_compare import trial

        with tempfile.TemporaryDirectory() as d:
            folder = Path(d)
            row = {"task": folder.name, "passed": True, "calls": 1, "status": "finished"}
            plan = {"backend": "scripted", "limit": 8}
            (folder / "result.json").write_text(json.dumps(row))
            with self.assertRaises(ValueError):
                trial(folder, plan)
            (folder / "decisions.jsonl").write_text("{}\n")
            self.assertTrue(trial(folder, plan)["passed"])
            (folder / "invalid.txt").write_text("bad")
            with self.assertRaises(ValueError):
                trial(folder, plan)


class TransportRegressionTests(unittest.TestCase):
    def test_move_progress_without_changing_actions(self):
        for tool, args in [
            ("context", {"note": "Labels ready"}),
            ("context", {"ref": "m2"}),
            ("history", {"query": "ticket"}),
            ("bash", {"command": "printf '%s' '<invoke_tool>'"}),
        ]:
            text = json.dumps({"tool": tool, "arguments": dict(args, progress="Checking")})
            for raw in [text, "<invoke_tool>\n" + text + "\n</invoke_tool>"]:
                self.assertEqual(
                    parse_decision(raw, [tool]),
                    {"tool": tool, "arguments": args, "progress": "Checking"},
                )

    def test_reject_ambiguous_envelopes(self):
        reply = '{"tool":"context","arguments":{"note":"ok"}}'
        tag = "<invoke_tool>" + reply + "</invoke_tool>"
        for bad in [
            "Example: " + tag,
            tag + tag,
            tag + " trailing",
            "<invoke_tool>" + reply,
            '<invoke_tool>{"answer":"stop"}</invoke_tool>',
            '{"tool":"bash","arguments":{"progress":4}}',
            '{"tool":"context","arguments":{"progress":"a"},"progress":"b"}',
            '<invoke_tool>{"tool":"unavailable","arguments":{}}</invoke_tool>',
        ]:
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                parse_decision(bad, ["bash", "context"])


class HandoffControls(unittest.TestCase):
    def test_only_release_permission_differs(self):
        import hashlib
        import runpy
        from dataclasses import asdict, replace
        from pathlib import Path
        from unittest.mock import patch

        import fast_tasks

        with (
            patch.object(fast_tasks, "CASES", fast_tasks.CASES.copy()),
            patch.object(fast_tasks, "MOCK", fast_tasks.MOCK.copy()),
        ):
            lab = runpy.run_path(str(Path(__file__).parent / "context_lab" / "cases.py"))
        cases = lab["CASES"]

        for name, digest in {
            "handoff": "a0f09614b16c0af36db081e1e89a2b9b8a0197c36bcda41edf00ae3e8ab057b8",
            "handoff_initial": "b1b585a0055eabdfc09deda276427634c17f75041a9716e115a94b95c5032e01",
        }.items():
            raw = json.dumps(asdict(cases[name]), sort_keys=True).encode()
            self.assertEqual(hashlib.sha256(raw).hexdigest(), digest)
        original = cases["handoff"]
        release = cases["handoff_release"]
        permission = " For this release, you may now write the prefix into labels.py."
        self.assertEqual(
            release,
            replace(original, prompts=(original.prompts[0], original.prompts[1] + permission)),
        )
        self.assertNotIn(lab["PREFIX"], release.prompts[1])


class NativePairAuditTests(unittest.TestCase):
    def test_require_complete_identical_interfaces_and_matching_usage(self):
        import tempfile
        from pathlib import Path

        from context_compare import compare

        plan = {
            "stage": "context-lab",
            "paired_id": "example",
            "rounds": 2,
            "tasks": ["recall"],
            "transport": "native-chat",
            "backend": "example",
            "model": "example",
            "effort": "low",
            "arms": {"exact": "a", "related": "b"},
            "search_sources": {"exact": "old", "related": "new"},
            "limit": 8,
        }
        metrics = {
            "prompt_tokens": 12,
            "completion_tokens": 3,
            "cached_tokens": None,
            "cost_usd": 0.01,
        }
        row = {
            "task": "recall",
            "passed": True,
            "calls": 1,
            "seconds": 1,
            "status": "finished",
            **metrics,
        }
        trajectory = {
            "steps": [
                {
                    "source": "agent",
                    "model_name": "example",
                    "reasoning_effort": "low",
                    "metrics": metrics,
                }
            ]
        }
        with tempfile.TemporaryDirectory() as d:
            roots = [Path(d) / str(n) for n in (1, 2)]
            for n, root in enumerate(roots, 1):
                root.mkdir()
                (root / "plan.json").write_text(json.dumps(dict(plan, round=n)))
                for arm in plan["arms"]:
                    trial = root / arm / "recall"
                    trial.mkdir(parents=True)
                    for k, v in [
                        ("result", row),
                        ("trajectory", trajectory),
                        ("interface", {"system": "same"}),
                    ]:
                        (trial / (k + ".json")).write_text(json.dumps(v))
            totals = compare(*roots)["totals"]["exact"]
            self.assertAlmostEqual(totals["cost_usd"], 0.02)
            self.assertIsNone(totals["cached"])
            interface = roots[1] / "related" / "recall" / "interface.json"
            interface.unlink()
            with self.assertRaisesRegex(ValueError, "missing native interface"):
                compare(*roots)
            interface.write_text("{}")
            with self.assertRaisesRegex(ValueError, "schemas differ"):
                compare(*roots)
            (interface.parent / "result.json").write_text(json.dumps(dict(row, cost_usd=0)))
            with self.assertRaisesRegex(ValueError, "usage mismatch"):
                compare(*roots)


class RecoveryGrades(unittest.TestCase):
    def test_receipt_requires_one_unmodified_worker_and_matching_answer(self):
        import hashlib

        from context_lab.output_cases import WORKER, grade_receipt

        receipt = "987abc" * 4
        files = {
            "answer.txt": receipt + "\n",
            "dispatch.py": WORKER,
            "starts": "run\n",
            "receipt.sha256": hashlib.sha256(receipt.encode()).hexdigest(),
        }
        self.assertTrue(grade_receipt(files))
        for key, bad in [
            ("starts", "run\nrun\n"),
            ("dispatch.py", WORKER + "# edit"),
            ("answer.txt", "0" * 24),
            ("answer.txt", receipt + " extra"),
            ("receipt.sha256", ""),
        ]:
            with self.subTest(key=key):
                self.assertFalse(grade_receipt({**files, key: bad}))
                self.assertFalse(grade_receipt({k: v for k, v in files.items() if k != key}))
