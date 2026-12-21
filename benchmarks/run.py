"""Run pinned Harness Leaderboard tasks with the local Manager binary."""

import argparse
import asyncio
import json
import os
import subprocess
import sys
import tomllib
from collections import Counter
from datetime import datetime
from pathlib import Path

from bench_auth import configured_token, prompt_token
from setup_model import EFFORT, MODEL, MODEL_ID, check_route

ROOT = Path(__file__).resolve().parent
RSTAN_LARGE_BYTES = 32_000_000_000
DATA = json.loads((ROOT / "datasets.json").read_text())


def stage_tasks(benchmark, stage):
    # The frozen community screen uses the entire Terminal-Bench pool.
    if stage == "light" and benchmark == "terminal-bench-2.1":
        stage = "full"
    return DATA[benchmark]["subsets"][stage]


def scored_reward(trial):
    # Harbor still runs the verifier after a deadline or nonzero agent exit.
    error = (trial.get("exception_info") or {}).get("exception_type")
    if error not in (None, "AgentTimeoutError", "NonZeroAgentExitCodeError"):
        return None
    value = ((trial.get("verifier_result") or {}).get("rewards") or {}).get("reward")
    return value if value is not None and value >= 0 else None


def agent_arch(machine):
    # Never use the host Python architecture, container image, or uname under QEMU.
    arch = {"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64", "amd64": "amd64"}.get(machine)
    if arch is None:
        raise SystemExit(f"Unsupported Docker architecture: {machine}. No trials started.")
    return arch


def docker():
    os.environ["DOCKER_DEFAULT_PLATFORM"] = "linux/amd64"
    # Keep the user's default Docker context untouched. Explicit overrides win.
    profile = Path.home() / ".colima/manager-bench/docker.sock"
    if not os.getenv("DOCKER_HOST") and not os.getenv("DOCKER_CONTEXT") and profile.parent.is_dir():
        if not profile.is_socket():
            raise SystemExit("Start the benchmark VM: colima start manager-bench --activate=false")
        os.environ["DOCKER_HOST"] = "unix://" + str(profile)
        print("Docker: Colima manager-bench", flush=True)
    if subprocess.run(
        ["docker", "compose", "version"], check=False, capture_output=True
    ).returncode:
        config = ROOT / ".cache/docker"
        if not (config / "cli-plugins/docker-compose").is_file():
            raise SystemExit("Install Docker Compose v2 first (docker compose version).")
        if not os.getenv("DOCKER_HOST") or os.getenv("DOCKER_CONTEXT"):
            os.environ["DOCKER_HOST"] = subprocess.check_output(
                ["docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}"],
                text=True,
            ).strip()
            os.environ.pop("DOCKER_CONTEXT", None)
        os.environ["DOCKER_CONFIG"] = str(config)


def check_capacity(tasks, cpu, memory):
    errors = []
    for task in tasks:
        spec = tomllib.loads((task.get_local_path() / "task.toml").read_text())
        env = spec["environment"]
        cpus, mb = env.get("cpus", 1), env.get("memory_mb", 0)
        if cpus > cpu or mb * 2**20 > memory:
            errors.append(f"{task.path.name}: needs {cpus} CPUs, {mb} MiB")
    if errors:
        raise SystemExit(
            f"Docker has {cpu} CPUs, {memory // 2**20} MiB. No trials started.\n"
            + "\n".join(errors)
        )


async def preflight(tasks):
    import httpx
    from harbor.tasks.client import TaskClient

    info = await asyncio.create_subprocess_exec(
        "docker", "info", "--format", "{{.NCPU}} {{.MemTotal}}", stdout=asyncio.subprocess.PIPE
    )
    output, _ = await info.communicate()
    if info.returncode:
        raise SystemExit("Docker is unavailable. No trials started.")
    cpu, memory = map(int, output.split())
    await TaskClient().download_tasks([t.get_task_id() for t in tasks])
    check_capacity(tasks, cpu, memory)
    print(f"Docker: {cpu} CPUs, {memory // 2**20} MiB · {len(tasks)} tasks fit", flush=True)
    try:
        async with httpx.AsyncClient(timeout=20, trust_env=False) as client:
            response = await client.get("https://router.huggingface.co/v1/models/" + MODEL_ID)
            response.raise_for_status()
            check_route(response.json()["data"])
    except (httpx.HTTPError, KeyError, ValueError) as exc:
        raise SystemExit(f"Cannot verify the HF model route: {exc}. No trials started.") from None


async def main(argv=None, *, experiment=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("stage", choices=["check", "smoke", "pilot", "light", "full"])
    parser.add_argument("--benchmark", choices=DATA, default="terminal-bench-2.1")
    parser.add_argument("--task", action="append", help="restrict to named tasks in this stage")
    parser.add_argument("--attempts", type=int, default=1)
    parser.add_argument("--concurrent", type=int, default=1)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument(
        "--interactive",
        action="store_true",
        help="run paid inference immediately with interactive credentials and compare results",
    )
    mode.add_argument("--live", action="store_true", help="allow paid Hugging Face model calls")
    args = parser.parse_args(argv)
    mock = args.stage == "check"
    if mock and (args.live or args.interactive or args.task):
        parser.error("check uses only the built-in fixture and mock model")
    if min(args.attempts, args.concurrent) < 1:
        parser.error("attempts and concurrent must be positive")
    dataset = DATA[args.benchmark]
    names = ["manager-check"] if mock else stage_tasks(args.benchmark, args.stage)
    if args.task:
        if set(args.task) - set(names):
            parser.error("task not in this stage")
        names = [name for name in names if name in args.task]
    large = bool(experiment and experiment["name"] == "rstan-32gb")
    label = "fixture" if mock else args.benchmark
    if large:
        if not mock and (
            names != ["rstan-to-pystan"]
            or args.benchmark != "terminal-bench-2.1"
            or args.concurrent != 1
        ):
            parser.error("32 GB is a separate, sequential RStan experiment only")
        label = "rstan-32gb-fixture" if mock else "rstan-32gb"
        print("32 GB memory experiment only; not a standard benchmark score.", flush=True)
    print(
        f"{label} | {len(names)} tasks x {args.attempts} = {len(names) * args.attempts} trials",
        flush=True,
    )
    if not mock and not args.live:
        print(", ".join(names))
    if not mock and not (args.live or args.interactive):
        print("Plan only. Set HLB_TOKEN and pass --live for billable inference.")
        return
    key = os.environ.pop("HLB_TOKEN", None)
    if args.live and not key:
        parser.error("--live requires HLB_TOKEN (dedicated inference-only token)")
    if args.live:
        key = configured_token(key)
    os.umask(0o077)
    os.environ["HARBOR_TELEMETRY"] = "0"
    docker()
    arch = agent_arch(
        (
            await asyncio.to_thread(
                subprocess.check_output,
                ["docker", "info", "--format", "{{.Architecture}}"],
                text=True,
            )
        ).strip()
    )
    print(f"Native Manager and relay: linux/{arch} · task images: linux/amd64", flush=True)
    from harbor.job import Job
    from harbor.models.job.config import JobConfig
    from harbor.models.trial.config import TaskConfig

    import manager_agent

    tasks = (
        [{"path": ROOT / "fixture/manager-check"}]
        if mock
        else [
            {
                "path": "tasks/" + name,
                "git_url": dataset["repo"],
                "git_commit_id": dataset["commit"],
            }
            for name in names
        ]
    )
    if not mock:
        print(f"{MODEL} · {EFFORT} effort · paid inference · no local spending cap", flush=True)
        tasks = [TaskConfig(**task) for task in tasks]
        await preflight(tasks)
    if experiment:
        if arch != "arm64" or manager_agent.SHELL_TIMEOUT_S != 900:
            raise SystemExit(
                "Unexpected experimental architecture or shell limit. No trials started."
            )
        if not mock:
            spec = tomllib.loads((tasks[0].get_local_path() / "task.toml").read_text())
            env = spec["environment"]
            if (env["cpus"], env["memory_mb"], spec["agent"]["timeout_sec"]) != (4, 8192, 1800):
                raise SystemExit("Unexpected RStan task limits. No trials started.")
        if args.interactive and not sys.stdin.isatty():
            raise SystemExit(
                f"Run make bench-{experiment['name']} in Manager's embedded terminal. No trials started."
            )
    if args.interactive:
        print("Selected:", ", ".join(names), f"({len(names) * args.attempts} trials)")
        key = prompt_token(key)
        if not key:
            print("Cancelled. No trials started.")
            return
    if not mock:
        manager_agent.provider_key = key
    job_name = datetime.now().strftime("%Y%m%d-%H%M%S-%f-") + args.stage
    kwargs = {"mock": mock, "agent_arch": arch}
    if large:
        job_name += "-32gb"
        kwargs["expected_memory_bytes"] = RSTAN_LARGE_BYTES
    config = JobConfig(
        job_name=job_name,
        jobs_dir=ROOT / "results",
        tasks=tasks,
        n_attempts=args.attempts,
        n_concurrent_trials=args.concurrent,
        agents=[
            {
                "import_path": "manager_agent:ManagerAgent",
                "model_name": MODEL,
                "kwargs": kwargs,
            }
        ],
    )
    if large:
        config.environment.extra_docker_compose = [ROOT / "memory_lab/rstan-32gb.yaml"]
    job = await Job.create(config)
    out = config.jobs_dir / job_name
    (out / "plan.json").write_text(
        json.dumps(
            {
                **({"experiment": experiment} if experiment else {}),
                "benchmark": label,
                "stage": args.stage,
                "agent_arch": arch,
                "shell_timeout_s": manager_agent.SHELL_TIMEOUT_S,
                "provider_429": None
                if mock
                else {
                    "backoff_s": manager_agent.BACKOFF_429_S,
                    "trial_wait_budget_s": manager_agent.MAX_429_WAIT_S,
                },
                "tasks": names,
                "attempts": args.attempts,
                "model": MODEL,
                "effort": EFFORT,
                "commit": None if mock else dataset["commit"],
            },
            indent=2,
        )
    )
    print("Results:", out, flush=True)
    await job.run()
    trials = [json.loads(p.read_text()) for p in out.glob("*/result.json")]
    if experiment and any(
        (trial.get("agent_info") or {}).get("version") != experiment["manager"][:16]
        for trial in trials
    ):
        raise SystemExit(f"Experimental build mismatch. Not a score. Inspect {out}")
    if len(trials) != len(names) * args.attempts or any(scored_reward(t) is None for t in trials):
        failures = Counter()
        for trial in trials:
            if scored_reward(trial) is None:
                err = trial.get("exception_info") or {}
                message = err.get("exception_message", "").strip().splitlines()
                reason = (
                    message[0]
                    if message and message[0].startswith("HF ")
                    else err.get("exception_type", "missing verifier reward")
                )
                failures[reason] += 1
        for reason, count in failures.items():
            print(f"{count} ungraded: {reason}", file=sys.stderr)
        raise SystemExit(f"Incomplete job, not a score. Inspect {out}")
    if mock and not all(
        not t["exception_info"]
        and scored_reward(t) == 1
        and t["agent_result"]["metadata"]["calls"] == manager_agent.MOCK_CALLS
        for t in trials
    ):
        raise SystemExit("Fixture did not pass")
    passes = sum(scored_reward(t) >= 1 for t in trials)
    print(
        f"{label}: {passes}/{len(trials)} passed"
        + (" (mock, not a leaderboard score)" if mock else "")
    )
    if not mock and not large:
        print(f"Compare: make bench-compare JOB=benchmarks/results/{job_name}", flush=True)
        if args.interactive:
            report = await asyncio.create_subprocess_exec(sys.executable, ROOT / "compare.py", out)
            if await report.wait():
                raise SystemExit(
                    "Results saved. Retry the comparison above without rerunning the trials."
                )


if __name__ == "__main__":
    asyncio.run(main())
