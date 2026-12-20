"""Offline controls for the planning adapter, not model quality tests."""

import json
import shlex
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import fast
from planning_lab import evaluate as lab


class PlanningControls(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.folder = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.case = lab.TASKS["rank"]
        self.req = {"messages": [{"role": "user", "content": "author-only"}]}

    def meter(self, arm):
        return lab.Planning(self.folder, self.case, arm, False)

    def stored(self, n):
        return json.loads((self.folder / f"input-{n}.json").read_text())

    async def test_roles_and_persistence(self):
        for arm in lab.ARMS:
            with self.subTest(arm=arm):
                m = self.meter(arm)
                await m.exchange(None, self.req)
                await m.exchange(None, self.req)
                self.assertEqual(m.calls, 2 + (arm != "freehand"))
                first = self.stored(1)
                if arm == "independent":
                    self.assertNotIn("author-only", str(first))
                    self.assertEqual(
                        first["request"],
                        {
                            "messages": [
                                {"role": "user", "content": json.dumps(lab.handoff(self.case))}
                            ]
                        },
                    )
                    self.assertNotIn(self.case.probe, first["request"]["messages"][0]["content"])
                else:
                    self.assertEqual(first["request"], self.req)
                for n in (m.calls - 1, m.calls):
                    self.assertEqual("approach" in self.stored(n)["request"], arm != "freehand")
                    self.assertEqual(lab.OPTION in self.stored(n)["system"], arm == "whiteboard")
                self.assertEqual(m.actions, ["WRITE", "DONE"])

    async def test_no_plan_needed_and_replacement(self):
        m = self.meter("whiteboard")
        with patch.object(
            m, "scripted", side_effect=["BASH\npwd", "PLAN\none", "PLAN\ntwo", "DONE\nOK"]
        ):
            await m.exchange(None, self.req)
            self.assertFalse(m.board)
            await m.exchange(None, self.req)
            self.assertEqual(self.stored(3)["request"]["approach"]["text"], "one")
            self.assertEqual(self.stored(4)["request"]["approach"]["text"], "two")
            self.assertEqual(m.actions, ["BASH", "DONE"])

    async def test_shared_budget(self):
        for arm in ("whiteboard", "required", "independent"):
            m = self.meter(arm)
            with patch.object(fast, "CALLS", 1), self.assertRaises(fast.LimitReached):
                await m.exchange(None, self.req)
            self.assertEqual(m.calls, 1)
            self.assertEqual(m.actions, [])

    def test_strict_envelope_and_literal_source(self):
        for raw in (
            "PLAN\nx",
            "I will edit\nWRITE\nfoo",
            "WRITE\n```python\npass\n```",
            "BASH\n",
            "BASH\na\0b",
        ):
            with self.assertRaises(ValueError):
                lab.action(raw, False)
        with self.assertRaises(ValueError):
            lab.action("PLAN\n" + "a" * 601, True)
        with self.assertRaises(ValueError):
            lab.reply("PLAN", "ignored", 1)
        source = "print('$(echo not-a-command)')\n# `exit 1`"
        fn = lab.reply("WRITE", source, 1)["choices"][0]["message"]["tool_calls"][0]["function"]
        self.assertEqual(shlex.split(json.loads(fn["arguments"])["command"])[2], source)

    def test_no_missing_or_duplicate_scores(self):
        with self.assertRaises(ValueError):
            lab.summary([])
        with self.assertRaises(ValueError):
            lab.summary([{"task": "pages", "arm": "freehand"}] * 4)
