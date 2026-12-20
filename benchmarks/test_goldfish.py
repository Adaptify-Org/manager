"""Independent checks of the synthetic review boundary. No Docker or provider."""

import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import fast
from goldfish_lab import evaluate as lab
from goldfish_lab.cases import CASES


class Goldfish(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.folder = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.case = CASES["ledger"]
        self.signal = {"peak_bytes": 3, "limit_bytes": 4, "exit": 0, "oom_kills": 0}
        self.req = {
            "messages": [{"role": "user", "content": "private author text"}],
            "tools": [{"function": {"name": "bash"}}],
        }

    def meter(self, arm):
        return lab.Handoff(self.folder, self.case, arm, lab.packet(self.case, self.signal), False)

    def test_trigger_has_no_case_name_or_grade(self):
        self.assertTrue(lab.triggered(self.signal))
        low = dict(self.signal, peak_bytes=2)
        self.assertFalse(lab.triggered(low))
        self.assertTrue(lab.triggered(dict(low, oom_kills=1)))
        self.assertTrue(lab.triggered(dict(low, exit=1)))

    async def test_optional_once_no_author_history_or_hidden_tests(self):
        m = self.meter("optional")
        reply = await m.exchange(None, self.req)
        self.assertTrue(m.requested and m.reviewed)
        self.assertEqual([x["role"] for x in m.records], ["author", "reviewer", "author"])
        self.assertEqual(
            reply["choices"][0]["message"]["tool_calls"][0]["function"]["name"], "bash"
        )
        self.assertEqual(self.req["tools"], [{"function": {"name": "bash"}}])
        req = json.loads((self.folder / "input-2.json").read_text())
        self.assertEqual(req["tools"], [])
        self.assertEqual(len(req["messages"]), 2)
        self.assertNotIn("private author text", str(req))
        data = json.loads(req["messages"][1]["content"])
        self.assertEqual(set(data), {"objective", "solution.py", "check.py", "execution"})
        self.assertNotIn(self.case.hidden, data.values())
        self.assertNotIn(self.case.reference, data.values())
        with self.assertRaises(RuntimeError):
            await m.review()

    async def test_clean_accept_silent_and_solo_never_reviews(self):
        self.case = CASES["ordered"]
        for arm in ("always", "trigger", "solo", "optional"):
            m = self.meter(arm)
            await m.exchange(None, self.req)
            self.assertEqual(m.reviewed, arm in ("trigger", "always"))
            req = json.loads((self.folder / f"input-{m.calls}.json").read_text())
            self.assertEqual(req["messages"], self.req["messages"])
            self.assertEqual(len(req["tools"]), 1 + int(arm == "optional"))

    async def test_independent_review_consumes_same_budget(self):
        m = self.meter("optional")
        with patch.object(fast, "CALLS", 2), self.assertRaises(fast.LimitReached):
            await m.exchange(None, self.req)
        self.assertEqual(m.calls, 2)
        self.assertEqual([x["role"] for x in m.records], ["author", "reviewer"])

    async def test_no_hidden_script_on_live_route_or_second_review(self):
        m = self.meter("optional")
        m.live = True
        with (
            patch.object(lab, "scripted", side_effect=AssertionError),
            patch.object(
                lab, "decision", return_value=('{"answer":"ok"}', {lab.MODEL: {}}, 1)
            ) as decision,
        ):
            await m.exchange(None, self.req)
            await m.exchange(None, self.req)
        self.assertFalse(m.reviewed)
        self.assertEqual([len(c.args[0]["tools"]) for c in decision.await_args_list], [2, 1])

    async def test_unavailable_tool_never_executed(self):
        m = self.meter("trigger")
        m.live = True
        with (
            patch.object(
                lab, "decision", return_value=('{"tool":"bash","arguments":{}}', {lab.MODEL: {}}, 1)
            ),
            self.assertRaises(ValueError),
        ):
            await m.exchange(None, self.req)
        self.assertEqual(m.calls, 1)
