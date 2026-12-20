"""Exercise the Harbor provider relay with no Docker or real inference."""

import asyncio
import io
import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, Mock, call, patch

import httpx
from harbor.models.agent.context import AgentContext

import manager_agent as agent


class RateLimits(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.enterContext(patch.object(agent, "provider_key", "fixture-secret"))
        self.stderr = self.enterContext(patch("sys.stderr", new_callable=io.StringIO))
        self.context = AgentContext()
        self.meter = agent.Meter(SimpleNamespace(mock=False), "task", self.context, retry_429=True)
        self.req = {"model": agent.MODEL, "reasoning_effort": agent.EFFORT, "messages": []}
        self.requests = []
        self.responses = []

        def respond(request):
            self.requests.append(request.content)
            item = self.responses.pop(0)
            if isinstance(item, Exception):
                raise item
            return item

        self.client = httpx.AsyncClient(transport=httpx.MockTransport(respond))
        self.addAsyncCleanup(self.client.aclose)

    def tearDown(self):
        for value in (
            self.stderr.getvalue(),
            self.context.model_dump_json(),
            str(self.meter.steps),
        ):
            self.assertNotIn("fixture-secret", value)

    @staticmethod
    def rejected(after=""):
        return httpx.Response(
            429, headers={"Retry-After": after}, json={"error": {"code": "fixture-secret"}}
        )

    @staticmethod
    def success(**message):
        return httpx.Response(
            200,
            json={
                "choices": [{"message": message}],
                "usage": {"prompt_tokens": 9, "completion_tokens": 3, "cost": 0.02},
            },
        )

    async def test_preserve_tool_result_and_bill_only_completions(self):
        self.responses = [
            self.success(
                tool_calls=[{"id": "run", "function": {"name": "bash", "arguments": "{}"}}]
            ),
            self.rejected("7"),
            self.rejected("bad header"),
            self.success(content="done"),
        ]
        with patch("manager_agent.asyncio.sleep") as sleep:
            await self.meter.exchange(self.client, self.req)
            self.req["messages"].append(
                {"role": "tool", "tool_call_id": "run", "content": "started"}
            )
            result = await self.meter.exchange(self.client, self.req)
        self.assertEqual(sleep.await_args_list, [call(7), call(4)])
        self.assertEqual(self.requests[1:], [self.requests[1]] * 3)
        self.assertEqual(result["choices"][0]["message"]["content"], "done")
        self.assertEqual(self.meter.calls, 2)
        self.assertEqual(len(self.meter.steps), 3)
        self.assertEqual(
            self.meter.steps[1]["observation"]["results"],
            [{"source_call_id": "run", "content": "started"}],
        )
        self.assertEqual(self.context.n_input_tokens, 18)
        self.assertEqual(self.context.n_output_tokens, 6)
        self.assertEqual(self.context.cost_usd, 0.04)
        self.assertEqual(self.context.metadata["calls"], 2)
        self.assertEqual(
            self.context.metadata["rate_limits"],
            [
                {"call": 2, "delay_s": 7, "retried": True},
                {"call": 2, "delay_s": 4, "retried": True},
            ],
        )

    async def test_exhaustion_preserves_ungraded_error(self):
        self.responses = [self.rejected()] * 6
        with (
            patch("manager_agent.asyncio.sleep") as sleep,
            self.assertRaisesRegex(RuntimeError, "HTTP 429") as error,
        ):
            await self.meter.exchange(self.client, self.req)
        self.assertNotIn("fixture-secret", str(error.exception))
        self.assertEqual(sleep.await_args_list, [call(s) for s in (2, 4, 8, 16, 32)])
        self.assertEqual(len(self.requests), 6)
        self.assertEqual(self.context.metadata["calls"], 0)
        self.assertFalse(self.context.metadata["rate_limits"][-1]["retried"])
        self.assertEqual(len(self.meter.steps), 1)

    async def test_retry_after_date_and_cumulative_trial_budget(self):
        self.responses = [
            self.rejected("Thu, 01 Jan 1970 00:01:50 GMT"),
            self.success(content="ok"),
            self.rejected("11"),
        ]
        with (
            patch("manager_agent.time.time", return_value=0.25),
            patch("manager_agent.asyncio.sleep") as sleep,
        ):
            await self.meter.exchange(self.client, self.req)
            with self.assertRaisesRegex(RuntimeError, "HTTP 429"):
                await self.meter.exchange(self.client, self.req)
        sleep.assert_awaited_once_with(110)
        self.assertEqual(self.context.metadata["calls"], 1)
        self.assertEqual(len(self.requests), 3)
        self.assertGreater(agent.retry_after_seconds("9" * 5000), agent.MAX_429_WAIT_S)

    async def test_no_retry_on_other_failures_or_development_screens(self):
        self.responses = [httpx.Response(code) for code in (401, 402, 403, 500, 503)]
        self.responses += [httpx.ReadTimeout("unknown delivery"), self.rejected()]
        with patch("manager_agent.asyncio.sleep") as sleep:
            for code in (401, 402, 403, 500, 503):
                with self.assertRaisesRegex(RuntimeError, f"HTTP {code}"):
                    await self.meter.exchange(self.client, self.req)
            with self.assertRaises(httpx.ReadTimeout):
                await self.meter.exchange(self.client, self.req)
            screen = agent.Meter(SimpleNamespace(mock=False), "task", AgentContext())
            with self.assertRaisesRegex(RuntimeError, "HTTP 429"):
                await screen.exchange(self.client, self.req)
        sleep.assert_not_awaited()
        self.assertEqual(len(self.requests), 7)

    async def test_harbor_deadline_cancels_wait_and_saves_trial(self):
        # Exercise the actual ManagerAgent lifecycle, including cancellation of
        # the child relay task while Manager is still waiting for its answer.
        logs = Path(self.enterContext(tempfile.TemporaryDirectory()))
        runner = SimpleNamespace(
            mock=False, logs_dir=logs, session_id="trial", version=lambda: "test"
        )
        env = SimpleNamespace(
            _run_docker_compose_command=AsyncMock(return_value=SimpleNamespace(stdout="a" * 12)),
            exec=AsyncMock(),
        )

        async def running(**kwargs):
            await asyncio.Event().wait()

        env.exec.side_effect = running
        proc = Mock(communicate=AsyncMock())
        proc.stdout.readline = AsyncMock(side_effect=[b"1234\n", json.dumps(self.req).encode()])
        self.responses = [self.rejected("60")]
        sleeping = asyncio.Event()

        async def backoff(delay):
            sleeping.set()
            await asyncio.Event().wait()

        with (
            patch("manager_agent.asyncio.create_subprocess_exec", return_value=proc),
            patch("manager_agent.httpx.AsyncClient", return_value=self.client),
            patch("manager_agent.asyncio.sleep", side_effect=backoff),
        ):
            task = asyncio.create_task(agent.ManagerAgent.run(runner, "task", env, self.context))
            try:
                await asyncio.wait_for(sleeping.wait(), timeout=1)
            finally:
                task.cancel()
                with self.assertRaises(asyncio.CancelledError):
                    await task
        self.assertEqual(len(self.requests), 1)
        env.exec.assert_awaited_once()
        proc.kill.assert_called_once()
        self.assertEqual(
            self.context.metadata["rate_limits"], [{"call": 1, "delay_s": 60, "retried": False}]
        )
        trajectory = (logs / "trajectory.json").read_text()
        self.assertNotIn("fixture-secret", trajectory)
        self.assertEqual(len(json.loads(trajectory)["steps"]), 1)
