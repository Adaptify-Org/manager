"""Fail-closed checks for the quick benchmark's grades and totals."""

import unittest
from types import SimpleNamespace
from unittest.mock import patch

import httpx
from harbor.models.agent.context import AgentContext

import fast
import manager_agent
from fast_tasks import CASES, JOB, LABEL, grade


class FastGrades(unittest.TestCase):
    def test_missing_outputs_and_incorrect_code(self):
        for name, case in CASES.items():
            with self.subTest(name=name):
                self.assertFalse(grade(name, {}, case.expected, {}))
                if case.probe:
                    outputs = {key: case.files[key] for key in case.outputs}
                    self.assertFalse(grade(name, outputs, "wrong answer", {}))
                    if name in ("multi", "tools"):
                        outputs[case.outputs[-1]] = "modified"
                        self.assertFalse(grade(name, outputs, case.expected, {}))

    def test_wrong_log_service(self):
        self.assertFalse(grade("log", {"errors.txt": "38\n1829\n3120\n"}, None, {}))

    def test_wrong_job(self):
        files = {
            "generate.sh": JOB,
            "starts": "start\nstart\n",
            "result.txt": "batch-47: 231\n",
            "answer.txt": "231",
        }
        self.assertFalse(grade("job", files, None, {}))
        files["starts"] = "start\n"
        self.assertTrue(grade("job", files, None, {}))
        self.assertFalse(grade("job", {**files, "answer.txt": "232"}, None, {}))
        files["generate.sh"] = "changed"
        self.assertFalse(grade("job", files, None, {}))

    def test_both_turns_required(self):
        self.assertFalse(grade("change", {"palette.txt": CASES["change"].expected}, None, {}))
        self.assertFalse(
            grade("change", {"palette.txt": "red\nblue\ngreen\n"}, None, {"initial": True})
        )
        for checks in ({}, {"discarded": True}, {"retrieved": True}):
            self.assertFalse(grade("recall", {"dispatch.txt": LABEL}, None, checks))

    def test_failure_cost_and_missing_usage(self):
        row = {
            "passed": True,
            "calls": 3,
            "seconds": 2,
            "prompt_tokens": 10,
            "cached_tokens": 4,
            "completion_tokens": 2,
            "cost_usd": 0.01,
        }
        failed = dict(row, passed=False)
        totals = fast.summarize([row, failed], 3)
        self.assertEqual(totals["cost_per_success_usd"], 0.02)
        self.assertEqual(totals["cache_fraction"], 0.4)
        self.assertIsNone(fast.summarize([failed], 2)["cost_per_success_usd"])
        failed["cost_usd"] = None
        self.assertIsNone(fast.summarize([row, failed], 3)["cost_usd"])


class FastLiveRequest(unittest.IsolatedAsyncioTestCase):
    async def test_pinned_route_without_mock_answers(self):
        def reply(request):
            import json

            data = json.loads(request.content)
            self.assertEqual(data["max_tokens"], 2048)
            self.assertEqual(data["model"], fast.MODEL)
            self.assertNotIn("fixture-secret", str(data))
            self.assertEqual(data["messages"], [{"role": "user", "content": "task"}])
            return httpx.Response(200, json={"choices": [{"message": {"content": "done"}}]})

        meter = manager_agent.Meter(
            SimpleNamespace(mock=False),
            "task",
            AgentContext(),
            max_output=fast.OUTPUT,
            mock_provider=lambda *_: self.fail("mock leaked"),
        )
        with patch.object(manager_agent, "provider_key", "fixture-secret"):
            async with httpx.AsyncClient(transport=httpx.MockTransport(reply)) as client:
                await meter.exchange(
                    client,
                    {
                        "model": fast.MODEL,
                        "reasoning_effort": fast.EFFORT,
                        "messages": [{"role": "user", "content": "task"}],
                    },
                )
        self.assertEqual(meter.calls, 1)
