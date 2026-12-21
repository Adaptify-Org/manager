import asyncio
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import httpx
from harbor.models.agent.context import AgentContext

import bench_auth
import compare
import manager_agent
import run
import screen


class TestSuite(unittest.TestCase):
    def test_capacity_never_drops_tasks(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            (path / "task.toml").write_text("[environment]\ncpus=4\nmemory_mb=8192\n")
            task = SimpleNamespace(path=Path("rstan-to-pystan"), get_local_path=lambda: path)
            for cpu, gib in [(2, 10), (4, 4)]:
                with self.assertRaisesRegex(SystemExit, "rstan-to-pystan"):
                    run.check_capacity([task], cpu, gib * 2**30)
            run.check_capacity([task], 4, 10 * 2**30)

    def test_retired_route(self):
        with self.assertRaisesRegex(SystemExit, "baseten"):
            run.check_route({"id": run.MODEL_ID, "providers": [{"provider": "zai-org"}]})

    def test_light_weights_and_coverage(self):
        tb, swe = screen.BENCHMARKS
        rows = {b: [(t, b == tb) for t in run.stage_tasks(b, "light")] for b in (tb, swe)}
        self.assertEqual((len(rows[tb]), len(rows[swe])), (87, 50))
        self.assertEqual(screen.rates(rows, 1), (0.5, 1.0, 0.0))
        rows[swe].pop()
        with self.assertRaisesRegex(ValueError, "incomplete"):
            screen.rates(rows, 1)

    def test_light_comparison_requires_same_build(self):
        with tempfile.TemporaryDirectory() as tmp:
            jobs = []
            for b in screen.BENCHMARKS:
                job = Path(tmp) / b
                jobs.append(job)
                job.mkdir()
                commit = run.DATA[b]["commit"]
                plan = {
                    "benchmark": b,
                    "tasks": run.stage_tasks(b, "light"),
                    "attempts": 1,
                    "model": run.MODEL,
                    "effort": run.EFFORT,
                    "commit": commit,
                }
                (job / "plan.json").write_text(json.dumps(plan))
                for name in plan["tasks"]:
                    trial = job / name
                    trial.mkdir()
                    record = {
                        "config": {
                            "task": {"path": "tasks/" + name, "git_commit_id": commit},
                            "agent": {"model_name": run.MODEL, "kwargs": {"mock": False}},
                        },
                        "agent_info": {"name": "manager", "version": "a"},
                        "agent_result": {},
                        "verifier_result": {"rewards": {"reward": 1}},
                        "agent_execution": {
                            "started_at": "2026-01-01T10:00:00",
                            "finished_at": "2026-01-01T10:00:05",
                        },
                    }
                    (trial / "result.json").write_text(json.dumps(record))
            self.assertEqual(screen.candidate(jobs), (1.0, 1.0, 1.0))
            record["agent_info"]["version"] = "b"
            (trial / "result.json").write_text(json.dumps(record))
            with self.assertRaisesRegex(ValueError, "identical Manager build"):
                screen.candidate(jobs)

    def test_launcher_replaces_shell_and_preserves_task(self):
        instruction = "task's literal $HOME, $(printf command), %s and `date`\nlast line"
        # Substitute a local stdin reader; its PID must be the launcher's PID.
        command = manager_agent.manager_command(instruction)
        self.assertIn("--shell-timeout-s 900 -p -", command)
        with tempfile.TemporaryDirectory() as tmp:
            reader = Path(tmp) / "reader"
            reader.write_text("#!/bin/bash\necho $$\ncat\n")
            reader.chmod(0o700)
            with subprocess.Popen(
                ["/bin/bash", "-c", command.replace("/tmp/manager", '"$1"', 1), "bash", reader],
                stdout=subprocess.PIPE,
                text=True,
            ) as proc:
                output, _ = proc.communicate(timeout=5)
                self.assertEqual(proc.returncode, 0)
                self.assertEqual(output, f"{proc.pid}\n{instruction}")

    def test_native_agent_arch(self):
        for name in ("aarch64", "arm64"):
            self.assertEqual(run.agent_arch(name), "arm64")
        for name in ("x86_64", "amd64"):
            self.assertEqual(run.agent_arch(name), "amd64")
        with self.assertRaises(SystemExit):
            run.agent_arch("other")

    def test_crashes_are_not_grades(self):
        for status, log in [
            (139, ""),
            (2, "SIGSEGV: segmentation violation"),
            (2, "info\nfatal error: found pointer to free object"),
        ]:
            with self.assertRaises(manager_agent.ManagerCrash):
                manager_agent.check_exit(status, log, 2)
        trial = {
            "exception_info": {"exception_type": "ManagerCrash"},
            "verifier_result": {"rewards": {"reward": 1}},
        }
        self.assertIsNone(run.scored_reward(trial))
        manager_agent.check_exit(0, "", 1)
        with self.assertRaises(manager_agent.NonZeroAgentExitCodeError):
            manager_agent.check_exit(2, "ordinary failure", 2)

    def test_scoring(self):
        t = {"verifier_result": {"rewards": {"reward": 1}}}
        self.assertEqual(run.scored_reward(t), 1)
        t["exception_info"] = {"exception_type": "AgentTimeoutError"}
        self.assertEqual(run.scored_reward(t), 1)
        t["verifier_result"]["rewards"]["reward"] = 0
        self.assertEqual(run.scored_reward(t), 0)
        t["verifier_result"]["rewards"]["reward"] = -1
        self.assertIsNone(run.scored_reward(t))
        t["exception_info"]["exception_type"] = "BuildError"
        self.assertIsNone(run.scored_reward(t))
        self.assertIsNone(run.scored_reward({}))

    def test_no_partial_score(self):
        passed = ("a", True, 120, 1, 0.01)
        failed = ("b", False, None, 2, None)
        self.assertIn("50.0%", compare.summary([passed, failed], ["a", "b"], 1))
        with self.assertRaises(ValueError):
            compare.summary([passed, passed], ["a", "b"], 1)

    def test_board_subsets(self):
        for name, sizes in [("terminal-bench-2.1", (3, 50, 87)), ("deep-swe", (3, 48, 108))]:
            subsets = run.DATA[name]["subsets"]
            for k, n in zip(("smoke", "pilot", "full"), sizes):
                self.assertEqual(len(set(subsets[k])), n)
                self.assertLessEqual(set(subsets[k]), set(subsets["full"]))

    @patch("bench_auth.mac_keychain", return_value=None)
    @patch("run.sys.stdin.isatty", return_value=True)
    @patch("bench_auth.getpass.getpass", return_value=" hf_fixture ")
    @patch("builtins.input")
    def test_live_command_needs_no_billing_prompt(self, confirm, secret, tty, store):
        confirm.side_effect = AssertionError("unexpected confirmation")
        self.assertEqual(run.prompt_token("hf_configured"), "hf_configured")
        secret.assert_not_called()
        store.assert_not_called()
        self.assertEqual(run.prompt_token(None), "hf_fixture")
        secret.side_effect = bench_auth.getpass.GetPassWarning()
        with self.assertRaisesRegex(SystemExit, "Cannot hide"):
            run.prompt_token(None)
        tty.return_value = False
        with self.assertRaisesRegex(SystemExit, "terminal"):
            run.prompt_token(None)

    @patch("bench_auth.mac_keychain", return_value=None)
    @patch("run.sys.stdin.isatty", return_value=True)
    @patch("builtins.input", return_value="yes")
    @patch("bench_auth.getpass.getpass")
    @patch("run.sys.stderr", new_callable=io.StringIO)
    @patch("run.sys.stdout", new_callable=io.StringIO)
    def test_reject_bad_paste_before_trials(self, out, err, secret, confirm, tty, store):
        bad = [
            "│ hf_private │",
            "hf_private│",
            "hf_private\nmore",
            "hf_private\x1b",
            "hf_",
            "private",
        ]
        secret.side_effect = [*bad, "hf_valid", "│ hf_private", ""]
        self.assertEqual(run.prompt_token(None), "hf_valid")
        self.assertIsNone(run.prompt_token(None))
        self.assertEqual(err.getvalue().count("No trials started"), len(bad) + 1)
        self.assertNotIn("private", out.getvalue() + err.getvalue())
        self.assertNotIn("hf_valid", out.getvalue() + err.getvalue())
        with self.assertRaisesRegex(SystemExit, "Invalid HLB_TOKEN") as caught:
            run.prompt_token("│ hf_private")
        self.assertNotIn("private", str(caught.exception))

    def test_bad_automated_token_exits_before_docker(self):
        with (
            patch.dict(os.environ, HLB_TOKEN="│ hf_private"),
            patch.object(sys, "argv", ["run.py", "smoke", "--live"]),
            patch("run.docker") as docker,
            patch("run.sys.stdout", new_callable=io.StringIO),
            self.assertRaisesRegex(SystemExit, "No trials started") as caught,
        ):
            asyncio.run(run.main())
        docker.assert_not_called()
        self.assertNotIn("private", str(caught.exception))

    def test_billing_guard(self):
        def cli(*args):
            return subprocess.run(
                [sys.executable, str(run.ROOT / "run.py"), *args],
                check=False,
                env={"PATH": os.environ["PATH"]},
                capture_output=True,
                text=True,
                timeout=10,
            )

        self.assertIn("Plan only", cli("smoke").stdout)
        self.assertIn("requires HLB_TOKEN", cli("smoke", "--live").stderr)
        self.assertNotEqual(cli("check", "--live").returncode, 0)
        self.assertNotEqual(cli("smoke", "--task", "../other").returncode, 0)


class BenchmarkLoginTest(unittest.TestCase):
    def setUp(self):
        self.enterContext(patch("bench_auth.sys.stdin.isatty", return_value=True))
        self.out = self.enterContext(patch("sys.stdout", new_callable=io.StringIO))
        self.err = self.enterContext(patch("sys.stderr", new_callable=io.StringIO))
        self.store = self.enterContext(patch("bench_auth.mac_keychain")).return_value
        self.store.get_password.return_value = None
        self.ask = self.enterContext(patch("builtins.input"))
        self.paste = self.enterContext(patch("bench_auth.getpass.getpass", return_value="hf_dummy"))
        self.entry = (bench_auth.SERVICE, bench_auth.ACCOUNT)

    def tearDown(self):
        self.assertNotIn("hf_dummy", self.out.getvalue() + self.err.getvalue())

    def test_save_then_reuse_without_billing_prompt(self):
        self.ask.side_effect = ["y"]
        self.assertEqual(run.prompt_token(None), "hf_dummy")
        self.store.set_password.assert_called_once_with(*self.entry, "hf_dummy")
        self.store.get_password.return_value = "hf_dummy"
        self.assertEqual(run.prompt_token(None), "hf_dummy")
        self.store.get_password.assert_called_with(*self.entry)
        self.paste.assert_called_once()
        self.ask.assert_called_once_with(
            "Save this token in macOS Keychain for future benchmarks? [y/N] "
        )

    def test_noninteractive_call_cannot_use_saved_token(self):
        with (
            patch("bench_auth.sys.stdin.isatty", return_value=False),
            self.assertRaises(SystemExit),
        ):
            run.prompt_token(None)
        self.store.get_password.assert_not_called()
        self.ask.assert_not_called()
        self.paste.assert_not_called()

    def test_one_time_is_default(self):
        self.ask.side_effect = [""]
        self.assertEqual(run.prompt_token(None), "hf_dummy")
        self.store.set_password.assert_not_called()

    def test_locked_keychain_never_overwritten(self):
        self.store.get_password.side_effect = OSError("hf_dummy")
        self.ask.side_effect = AssertionError("unexpected confirmation")
        self.assertEqual(run.prompt_token(None), "hf_dummy")
        self.store.set_password.assert_not_called()

    def test_saved_format_and_storage_errors(self):
        self.ask.side_effect = ["yes"]
        self.store.get_password.return_value = "│ hf_dummy"
        with self.assertRaisesRegex(SystemExit, "bench-login"):
            run.prompt_token(None)
        self.store.get_password.return_value = None
        self.store.set_password.side_effect = OSError("hf_dummy")
        with self.assertRaisesRegex(SystemExit, "No trials started") as caught:
            run.prompt_token(None)
        self.assertNotIn("hf_dummy", str(caught.exception))

    def test_login_and_logout_only_target_benchmark_entry(self):
        with patch.object(sys, "argv", ["bench_auth.py", "login"]):
            bench_auth.main()
        self.store.set_password.assert_called_once_with(*self.entry, "hf_dummy")
        with patch.object(sys, "argv", ["bench_auth.py", "logout"]):
            bench_auth.main()
        self.store.delete_password.assert_called_once_with(*self.entry)
        self.store.get_password.assert_not_called()
        self.ask.assert_not_called()


class RelayTest(unittest.IsolatedAsyncioTestCase):
    async def test_pinned_request(self):
        def reply(request):
            self.assertEqual(str(request.url), "https://router.huggingface.co/v1/chat/completions")
            self.assertEqual(request.headers["authorization"], "Bearer fake-token")
            payload = json.loads(request.content)
            self.assertEqual(payload["model"], "zai-org/GLM-5.3-Flash:baseten")
            self.assertEqual(payload["max_tokens"], 131072)
            self.assertNotIn("url", payload)
            self.assertNotIn("fake-token", str(payload))
            return httpx.Response(
                200,
                json={
                    "choices": [{"message": {"content": "ok"}}],
                    "usage": {"prompt_tokens": 10, "completion_tokens": 2, "cost": 0.02},
                },
            )

        req = {
            "model": manager_agent.MODEL,
            "reasoning_effort": "low",
            "messages": [],
            "url": "other",
        }
        meter = manager_agent.Meter(SimpleNamespace(mock=False), "task", AgentContext())
        with patch.object(manager_agent, "provider_key", "fake-token"):
            async with httpx.AsyncClient(transport=httpx.MockTransport(reply)) as client:
                for field, value in [
                    ("model", "other"),
                    ("reasoning_effort", "high"),
                    ("stream", True),
                ]:
                    with self.assertRaises(ValueError):
                        await meter.exchange(client, dict(req, **{field: value}))
                await meter.exchange(client, req)
        self.assertEqual(meter.context.cost_usd, 0.02)
        self.assertEqual(meter.calls, 1)
        self.assertNotIn("fake-token", str(meter.steps))
