import asyncio
import json
import tempfile
import unittest
import uuid
from collections import Counter
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import httpx
from harbor.job import JobPlan
from harbor.models.agent.context import AgentContext

import manager_agent
from smoke_lab import agent, run_pair


class SmokePair(unittest.IsolatedAsyncioTestCase):
    def test_trial_roster(self):
        tasks = [
            run_pair.TaskConfig(
                path="tasks/" + n, git_url=run_pair.DATA["repo"], git_commit_id=run_pair.COMMIT
            )
            for n in run_pair.NAMES
        ]
        cfg = run_pair.config("pilot", tasks, False, "arm64")
        trials = JobPlan.build_trial_configs(cfg, tasks, job_id=uuid.uuid4())
        self.assertEqual(len(trials), 18)
        self.assertEqual(cfg.n_concurrent_trials, 1)
        self.assertEqual(
            Counter((t.task.path.name, t.agent.import_path) for t in trials),
            Counter({(n, a): 3 for n in run_pair.NAMES for a in run_pair.ARMS.values()}),
        )
        for trial in trials:
            self.assertIsNone(trial.environment.override_memory_mb)
            self.assertFalse(trial.environment.extra_docker_compose)
            self.assertIsNone(trial.agent.override_timeout_sec)
            self.assertFalse(trial.verifier.disable)
            self.assertEqual(trial.task.git_commit_id, run_pair.COMMIT)

    async def test_parallel_once_and_combined_meter(self):
        folder = Path(self.enterContext(tempfile.TemporaryDirectory()))
        runner = SimpleNamespace(
            session_id="session",
            version=lambda: "version",
            planning=True,
            mock=False,
            logs_dir=folder,
            sources="initial code",
        )
        meter = agent.PairMeter(runner, "initial objective", AgentContext(), retry_429=True)
        req = {
            "model": agent.MODEL,
            "reasoning_effort": agent.EFFORT,
            "messages": [
                {"role": "system", "content": "author private"},
                {"role": "user", "content": "[harness] Initial workspace snapshot data"},
                {"role": "user", "content": "task"},
            ],
            "tools": [],
        }
        started = asyncio.Event()
        authors = []
        planners = []

        async def route(r):
            body = json.loads(r.content)
            text = "done"
            if body["messages"][0]["content"] == agent.BRIEF:
                self.assertNotIn("tools", body)
                self.assertNotIn("private", str(body))
                self.assertIn("initial code", str(body))
                self.assertIn("initial objective", str(body))
                planners.append(body)
                text = "x" * 1200
                started.set()
            else:
                authors.append(body)
                await asyncio.wait_for(started.wait(), 1)
            return httpx.Response(
                200,
                json={
                    "choices": [{"message": {"content": text}}],
                    "usage": {"prompt_tokens": 101, "completion_tokens": 11, "cost": 0.01},
                },
            )

        with patch.object(manager_agent, "provider_key", "fixture-only"):
            async with httpx.AsyncClient(transport=httpx.MockTransport(route)) as client:
                for _ in range(3):
                    await meter.exchange(client, req)
        self.assertEqual(len(planners), 1)
        self.assertIs(meter.retry_budget, meter.planner.retry_budget)
        self.assertEqual([agent.NOTICE in str(a) for a in authors], [False, True, False])
        self.assertEqual(len(meter.note), 900)
        meter.save()
        self.assertEqual(meter.context.metadata["calls"], 4)
        self.assertEqual(meter.context.n_input_tokens, 404)
        self.assertEqual(meter.context.n_output_tokens, 44)
        self.assertAlmostEqual(meter.context.cost_usd, 0.04)
        self.assertNotIn("fixture-only", (folder / "planning.json").read_text())
