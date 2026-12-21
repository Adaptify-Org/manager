"""Compare a fixed Manager binary with and without independent planning, in Harbor."""

import argparse
import asyncio
import fcntl
import json
import os
import subprocess
import sys
import tempfile
from collections import Counter
from datetime import datetime
from pathlib import Path

from harbor.job import Job
from harbor.models.job.config import JobConfig
from harbor.models.trial.config import TaskConfig

import manager_agent
import run
from smoke_lab.agent import BRIEF

ARMS = {"solo": "smoke_lab.agent:Solo", "goldfish": "smoke_lab.agent:Goldfish"}
DATA = run.DATA["terminal-bench-2.1"]
NAMES = ["configure-git-webserver", "portfolio-optimization", "rstan-to-pystan"]
COMMIT = "d49e28f1e4ddd13d289e85a5f312a66750951932"
# About one hour each at concurrency one. Chosen on 20 December 2026 from published
# GLM low trials of other harnesses (40-70% pass, short); never run with Manager before.
BATCHES = {
    "1": ["pypi-server", "kv-store-grpc", "cancel-async-tasks"],
    "2": ["headless-terminal", "sparql-university"],
    "3": ["pytorch-model-cli", "torch-tensor-parallelism"],
    "4": ["overfull-hbox", "dna-insert"],
    "5": ["financial-document-processor", "gcode-to-text"],
}


def config(name, tasks, check, arch, attempts=3):
    return JobConfig(
        job_name=name,
        jobs_dir=run.ROOT / "results",
        tasks=tasks,
        n_attempts=1 if check else attempts,
        n_concurrent_trials=1,
        agents=[
            {
                "import_path": path,
                "model_name": run.MODEL,
                "kwargs": {"mock": check, "agent_arch": arch},
            }
            for path in ARMS.values()
        ],
    )


def report(out, plan):
    rows = []
    for path in sorted(out.glob("*/result.json")):
        t = json.loads(path.read_text())
        info = t.get("agent_info") or {}
        arm = info.get("name", "").removeprefix("manager-")
        task = Path(t["config"]["task"]["path"]).name
        a = t.get("agent_result") or {}
        m = a.get("metadata") or {}
        reward = run.scored_reward(t)
        reason = (t.get("exception_info") or {}).get("exception_type")
        if (
            info.get("version") != plan["build"][:16]
            or arm not in ARMS
            or t["config"]["agent"]["import_path"] != ARMS[arm]
        ):
            raise SystemExit("Mismatched agent build or policy; inspect " + str(path))
        if reward is not None:
            if (
                m.get("planner_calls") != int(arm == "goldfish")
                or m.get("calls") != m["author_calls"] + m["planner_calls"]
            ):
                raise SystemExit("Incomplete usage accounting; inspect " + str(path))
            if plan["mock"] and (
                m["author_calls"] != manager_agent.MOCK_CALLS
                or m.get("delivered_on_request") != (2 if arm == "goldfish" else None)
                or a["n_input_tokens"] != 1500 + 17 * m["planner_calls"]
            ):
                raise SystemExit("Unexpected fixture accounting")
        times = t.get("agent_execution") or {}
        seconds = (
            (
                datetime.fromisoformat(times["finished_at"])
                - datetime.fromisoformat(times["started_at"])
            ).total_seconds()
            if times.get("finished_at") and times.get("started_at")
            else None
        )
        rows.append(
            {
                "trial": path.parent.name,
                "arm": arm,
                "task": task,
                "reward": reward,
                "error": reason,
                "seconds": seconds,
                "usd": a.get("cost_usd"),
                "input": a.get("n_input_tokens"),
                "output": a.get("n_output_tokens"),
                "accounting": m,
            }
        )
    (out / "comparison.json").write_text(json.dumps(rows, indent=2))
    expected = Counter({(arm, task): plan["attempts"] for task in plan["tasks"] for arm in ARMS})
    if Counter((r["arm"], r["task"]) for r in rows) != expected or any(
        r["reward"] is None for r in rows
    ):
        raise SystemExit(f"Incomplete comparison, not a score. All trials retained at {out}")
    for arm in ARMS:
        group = [r for r in rows if r["arm"] == arm]
        print(
            arm,
            f"{sum(r['reward'] >= 1 for r in group)}/{len(group)} passed",
            "·",
            sum(r["accounting"]["calls"] for r in group),
            "calls including planning",
            "·",
            sum(bool(r["accounting"].get("delivered_on_request")) for r in group),
            "plans delivered",
            flush=True,
        )
    if plan["mock"] and any(r["reward"] != 1 or r["error"] for r in rows):
        raise SystemExit("Fixture failed")


def pool():
    """Sum completed batch jobs. Arms are paired within a job, not across builds."""
    rows, builds, skipped = [], set(), []
    for path in sorted((run.ROOT / "results").glob("*-goldfish-batch/plan.json")):
        plan = json.loads(path.read_text())
        file = path.with_name("comparison.json")
        if plan["mock"] or plan["brief"] != BRIEF or plan["model"] != run.MODEL:
            continue
        job = json.loads(file.read_text()) if file.exists() else []
        if len(job) != len(plan["tasks"]) * 2 * plan["attempts"] or any(
            r["reward"] is None for r in job
        ):
            skipped.append(path.parent.name)
            continue
        rows += job
        builds.add(plan["build"][:16])
    tasks = sorted({r["task"] for r in rows})

    def score(arm, task=None):
        group = [r for r in rows if r["arm"] == arm and task in (None, r["task"])]
        return f"{sum(r['reward'] >= 1 for r in group)}/{len(group)}"

    for task in [*tasks, None]:
        print(f"{task or 'TOTAL':32s}", *(f"{arm} {score(arm, task):7s}" for arm in ARMS))
    print(len(builds), "Manager build(s) ·", "incomplete jobs left out:", skipped or "none")
    return rows


async def launch(check, work, names=None, attempts=3):
    key = os.environ.pop("HLB_TOKEN", None)
    os.environ["HARBOR_TELEMETRY"] = "0"
    run.docker()
    if (await asyncio.to_thread(subprocess.check_output, ["docker", "ps", "-q"])).strip():
        raise SystemExit("Docker busy. No trials launched.")
    arch = run.agent_arch(
        (
            await asyncio.to_thread(
                subprocess.check_output,
                ["docker", "info", "--format", "{{.Architecture}}"],
                text=True,
            )
        ).strip()
    )
    if DATA["commit"] != COMMIT or run.stage_tasks("terminal-bench-2.1", "smoke") != NAMES:
        raise SystemExit("Unexpected task revision or roster")
    stage = "goldfish-batch" if names else "goldfish-smoke"
    names = ["manager-check"] if check else names or NAMES
    if not check and not set(names) <= set(run.stage_tasks("terminal-bench-2.1", "full")):
        raise SystemExit("Unknown task. No trials started.")
    tasks = (
        [TaskConfig(path=run.ROOT / "fixture/manager-check")]
        if check
        else [
            TaskConfig(path="tasks/" + n, git_url=DATA["repo"], git_commit_id=COMMIT) for n in names
        ]
    )
    if not check:
        await run.preflight(tasks)
    binaries = work / f"linux-{arch}"
    binaries.mkdir()
    for name, pkg in [("manager", "./cmd/manager"), ("relay", "./benchmarks/relay")]:
        await asyncio.to_thread(
            subprocess.run,
            ["go", "build", "-trimpath", "-mod=readonly", "-o", str(binaries / name), pkg],
            env=dict(os.environ, GOOS="linux", GOARCH=arch, CGO_ENABLED="0"),
            cwd=run.ROOT.parent,
            check=True,
        )
    import hashlib

    def digest(p):
        return hashlib.sha256(p.read_bytes()).hexdigest()

    name = datetime.now().strftime("%Y%m%d-%H%M%S-%f-") + (
        "goldfish-check" if check else stage
    )
    cfg = config(name, tasks, check, arch, attempts)
    plan = {
        "stage": stage,
        "benchmark": "goldfish-pair",
        "mock": check,
        "tasks": names,
        "attempts": cfg.n_attempts,
        "arms": ARMS,
        "model": run.MODEL,
        "effort": run.EFFORT,
        "arch": arch,
        "commit": None if check else COMMIT,
        "build": digest(binaries / "manager"),
        "relay": digest(binaries / "relay"),
        "brief": BRIEF,
        "shell_timeout_s": manager_agent.SHELL_TIMEOUT_S,
        "sources": {
            n: digest(run.ROOT / n)
            for n in ["manager_agent.py", "smoke_lab/agent.py", "smoke_lab/run_pair.py"]
        },
    }
    print(
        "Goldfish vs solo ·",
        plan["build"][:16],
        "·",
        len(names) * 2 * cfg.n_attempts,
        "trials ·",
        "mock only" if check else "paid GLM low · original limits · no local spending cap",
        flush=True,
    )
    if not check:
        if not sys.stdin.isatty():
            raise SystemExit("Run this make target in a terminal. No trials started.")
        manager_agent.provider_key = run.prompt_token(key)
        if not manager_agent.provider_key:
            raise SystemExit("Cancelled. No trials started.")
    manager_agent.BIN = work
    job = await Job.create(cfg)
    out = cfg.jobs_dir / name
    (out / "plan.json").write_text(json.dumps(plan, indent=2))
    print("Results:", out, flush=True)
    await job.run()
    report(out, plan)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true")
    mode.add_argument("--interactive", action="store_true")
    mode.add_argument("--pool", action="store_true", help="sum completed batch jobs")
    parser.add_argument("--batch", choices=BATCHES, help="one-hour task batch instead of smoke")
    parser.add_argument("--attempts", type=int, default=3, choices=range(1, 6))
    args = parser.parse_args()
    if args.pool:
        pool()
        return
    names = BATCHES[args.batch] if args.batch else None
    if args.check and names or not names and args.attempts != 3:
        parser.error("--batch needs --interactive; --attempts needs --batch")
    os.umask(0o077)
    cache = run.ROOT / ".cache"
    cache.mkdir(exist_ok=True)
    original = manager_agent.BIN
    with (cache / "fast.lock").open("a") as lock, tempfile.TemporaryDirectory(dir=cache) as tmp:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit("Experiment busy; no duplicate launched.") from None
        try:
            asyncio.run(launch(args.check, Path(tmp).resolve(), names, args.attempts))
        finally:
            manager_agent.provider_key = None
            manager_agent.BIN = original


if __name__ == "__main__":
    main()
