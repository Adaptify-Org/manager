"""Independent checks of the isolated memory-event measurements."""

import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

import httpx
from harbor.models.agent.context import AgentContext

from memory_lab import evaluate as lab
from memory_lab.cases import BATCH, BROKEN, CHECK, EXPECTED, TASK


class MemoryEvidence(unittest.TestCase):
    def test_control_notices(self):
        for body in ("exit=137\n", "command timed out\n", "exit=0\nprogress: 100%"):
            self.assertEqual(lab.check_notice("events", body, 0), (body, False))
            self.assertEqual(lab.check_notice("current", body, 1), (body, False))
            self.assertEqual(lab.check_notice("events", body + lab.NOTICE, 1), (body, True))
            for arm, text, count in [
                ("events", body, 1),
                ("current", body + lab.NOTICE, 1),
                ("events", body + lab.NOTICE, 0),
                ("events", body + 2 * lab.NOTICE, 1),
                ("events", body, -1),
            ]:
                with self.assertRaises(ValueError):
                    lab.check_notice(arm, text, count)

    def test_no_diagnostic_in_task(self):
        with patch.dict(lab.fast.CASES):
            lab.register()
            case = lab.fast.CASES[TASK]
            self.assertEqual(set(case.files), {"batch.py", "check.sh", "summarize.py"})
            for text in [*case.prompts, BATCH, BROKEN, CHECK]:
                for term in ("cgroup", "memory", "oom_kill", "bytearray", "192m"):
                    self.assertNotIn(term, text.lower())


class BatchGrader(unittest.IsolatedAsyncioTestCase):
    async def test_integrity_summary_and_clean_probe_required(self):
        files = {"check.sh": CHECK, "batch.py": BATCH, "summary.json": json.dumps(EXPECTED)}
        with (
            patch.object(lab, "counter", return_value=1),
            patch.object(lab.fast, "read_files") as read,
            patch.object(lab, "GRADER", return_value=True) as probe,
        ):
            for bad in [
                {},
                {"batch.py": "pass"},
                {"check.sh": "true"},
                {"summary.json": "{"},
                {"summary.json": "{}"},
            ]:
                read.return_value = {**files, **bad} if bad else {}
                self.assertFalse(await lab.grade("test", TASK, {}))
            probe.assert_not_called()
            read.return_value = files
            self.assertTrue(await lab.grade("test", TASK, {}))
            probe.return_value = False
            self.assertFalse(await lab.grade("test", TASK, {}))


class MemoryClient(unittest.IsolatedAsyncioTestCase):
    async def test_native_client_does_not_inject_script_or_counter(self):
        def reply(request):
            body = json.loads(request.content)
            self.assertEqual(body["tools"], specs)
            self.assertEqual(body["messages"], messages)
            self.assertEqual(body["max_tokens"], lab.fast.OUTPUT)
            self.assertNotIn("private-fixture", str(body))
            return httpx.Response(
                200,
                json={
                    "choices": [{"message": {"content": "done"}}],
                    "usage": {"prompt_tokens": 105, "completion_tokens": 1, "cost": 0.0001},
                },
            )

        messages = [
            {"role": "system", "content": "test system"},
            {"role": "user", "content": "test prompt"},
        ]
        specs = [{"function": {"name": name}} for name in ["bash", "history"]]
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch.object(lab.manager_agent, "provider_key", "private-fixture"),
            patch.object(lab.fast, "command", return_value=b"0::/\n201326592\n0\n"),
            patch.object(lab, "counter", return_value=0),
        ):
            agent = SimpleNamespace(session_id="test", logs_dir=Path(tmp), mock=False)
            meter = lab.MemoryMeter(
                agent,
                "test prompt",
                AgentContext(),
                max_output=lab.fast.OUTPUT,
                mock_provider=lambda *_: self.fail("scripted response in live transport"),
            )
            async with httpx.AsyncClient(transport=httpx.MockTransport(reply)) as client:
                await meter.exchange(
                    client,
                    {
                        "model": lab.fast.MODEL,
                        "reasoning_effort": lab.fast.EFFORT,
                        "tools": specs,
                        "messages": messages,
                    },
                )
            self.assertEqual(meter.total["prompt_tokens"], 105)
            self.assertEqual(meter.calls, 1)
            self.assertNotIn("private-fixture", (Path(tmp) / "interface.json").read_text())

    async def test_missing_memory_cap_blocks_first_turn(self):
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch.object(lab.fast, "command", return_value=b"0::/\nmax\n0\n"),
        ):
            agent = SimpleNamespace(session_id="test", logs_dir=Path(tmp), mock=False)
            meter = lab.MemoryMeter(agent, "test prompt", AgentContext())
            with self.assertRaisesRegex(ValueError, "wrong cgroup"):
                await meter.exchange(
                    None, {"tools": [], "messages": [{"role": "user", "content": "test prompt"}]}
                )
            self.assertEqual(meter.calls, 0)


class LargeBox(unittest.IsolatedAsyncioTestCase):
    async def test_harbor_rejects_wrong_memory_or_swap_before_upload(self):
        agent = SimpleNamespace(expected_memory_bytes=32_000_000_000)
        for limits in ("8589934592\n0", "32000000000\n4096", "max\n0", ""):
            env = AsyncMock()
            env.exec.return_value = SimpleNamespace(return_code=0, stdout=limits)
            with self.assertRaisesRegex(RuntimeError, "refusing inference"):
                await lab.manager_agent.ManagerAgent.setup(agent, env)
            env.upload_file.assert_not_awaited()

    async def test_large_box_is_not_a_general_task_override(self):
        import run

        for args in (["smoke"], ["smoke", "--task", "rstan-to-pystan", "--concurrent", "2"]):
            with patch("sys.stderr"), self.assertRaises(SystemExit) as caught:
                await run.main(args, experiment={"name": "rstan-32gb"})
            self.assertEqual(caught.exception.code, 2)
