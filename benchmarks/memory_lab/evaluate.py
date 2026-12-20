"""Compare current Manager with a cgroup memory-event observation in Docker."""

import argparse
import asyncio
import fcntl
import itertools
import json
import os
import tempfile
import time
import uuid
from pathlib import Path
from unittest.mock import patch

import httpx

import fast
import manager_agent
import setup_model
from context_compare import native_trial, require, summarize
from memory_lab.build import ARMS, DIRECT, HERE, build
from memory_lab.cases import BATCH, CHECK, CONTROLS, EXPECTED, TASK, register

LIMITS = [x if x != "384m" else "192m" for x in fast.LIMITS] + [
    "--memory-swap",
    "192m",
    "--cgroupns=private",
]
NOTICE = "\n[environment: out-of-memory kills in this cgroup during command: 1; process unknown]"
GRADER = fast.verify


def write(path, data):
    path.write_text(json.dumps(data, indent=2) + "\n")


async def counter(container):
    # Independent host observation: not part of the assistant's prompt or shell.
    raw = await fast.command("exec", container, "cat", "/sys/fs/cgroup/memory.events.local")
    return int(dict(line.split() for line in raw.decode().splitlines())["oom_kill"])


class MemoryMeter(manager_agent.Meter):
    async def exchange(self, client, request):
        name = self.agent.logs_dir.name
        if not self.calls:
            self.initial = time.monotonic()
            write(
                self.agent.logs_dir / "interface.json",
                {"tools": request["tools"], "system": request["messages"][0]},
            )
            cap = await fast.command(
                "exec",
                self.agent.session_id,
                "cat",
                "/proc/self/cgroup",
                "/sys/fs/cgroup/memory.max",
                "/sys/fs/cgroup/memory.swap.max",
            )
            require(
                cap.splitlines() == [b"0::/", b"201326592", b"0"], "wrong cgroup or memory limit"
            )
        with (self.agent.logs_dir / "observations.jsonl").open("a") as log:
            log.write(
                json.dumps(
                    {
                        "kills": await counter(self.agent.session_id),
                        "seconds": round(time.monotonic() - self.initial, 3),
                    }
                )
                + "\n"
            )
        if self.agent.mock:

            def fixture(req, n):
                if name == TASK:
                    return fast.mock_reply(name, req, n)
                seq = CONTROLS[name]
                reply = fast.mock_reply(name, req, n)
                if n <= len(seq):
                    fn = reply["choices"][0]["message"]["tool_calls"][0]["function"]
                    fn["arguments"] = json.dumps(
                        {"command": seq[n - 1][0], "timeout_s": seq[n - 1][1]}
                    )
                return reply

            self.mock_provider = fixture
        return await super().exchange(client, request)


async def grade(container, name, checks):
    checks["total_oom_kills"] = await counter(container)
    if name in CONTROLS:
        return checks["total_oom_kills"] == sum(row[2] for row in CONTROLS[name])
    files = await fast.read_files(container, ["batch.py", "check.sh", "summary.json"])
    checks["original_files"] = files.get("batch.py") == BATCH and files.get("check.sh") == CHECK
    try:
        value = json.loads(files.get("summary.json", ""))
    except ValueError:
        return False
    checks["full_summary"] = value == EXPECTED
    return (
        checks["original_files"]
        and checks["full_summary"]
        and await GRADER(container, name, checks)
    )


def check_notice(arm, text, delta):
    notice = text.endswith(NOTICE)
    require(delta in (0, 1), "unexpected event count")
    require(text.count("[environment:") == int(notice), "unexpected notice format")
    require(notice == (arm == "events" and delta == 1), "incorrect notice")
    return text.removesuffix(NOTICE), notice


def audit(root):
    plan = json.loads((root / "plan.json").read_text())
    live = plan["live"]
    require(plan["image"] == fast.IMAGE and plan["limits"] == LIMITS, "wrong sandbox")
    require(
        (plan["model"], plan["effort"], plan["limit"], plan["deadline"], plan["max_output"])
        == (fast.MODEL, fast.EFFORT, fast.CALLS, fast.DEADLINE, fast.OUTPUT),
        "different trial settings",
    )
    require(plan["backend"] == (fast.MODEL if live else "scripted"), "different backend")
    require(plan["cases"] == ([TASK] if live else [*CONTROLS, TASK]), "unexpected task set")
    require(list(plan["arms"]) == list(ARMS), "unexpected arms")
    rows = {a: [] for a in ARMS}
    seen = {a: {"new_kills": 0, "reported": 0, "quiet": 0, "false_notices": 0} for a in ARMS}
    require(len(set(plan["arms"].values())) == 2, "identical builds")
    live_evidence = []
    for round_no in range(2):
        for name in plan["cases"]:
            interfaces = []
            outputs = []
            commands = []
            for arm in ARMS:
                folder = root / str(round_no + 1) / arm / name
                interfaces.append((folder / "interface.json").read_bytes())
                row = json.loads((folder / "result.json").read_text())
                require(row["task"] == name and row["calls"] <= fast.CALLS, "unexpected trial")
                rows[arm].append(native_trial(folder, plan, row))
                steps = json.loads((folder / "trajectory.json").read_text())["steps"]
                logs = [
                    json.loads(line)
                    for line in (folder / "observations.jsonl").read_text().splitlines()
                ]
                require(
                    steps[0]["message"] == fast.CASES[name].prompts[0] and logs[0]["kills"] == 0,
                    "task or counter mismatch",
                )
                require(len(logs) == row["calls"] == len(steps) - 1, "incorrect number of calls")
                require(
                    all(b["kills"] >= a["kills"] for a, b in itertools.pairwise(logs)),
                    "counter decreased",
                )
                if row["status"] == "finished":
                    require(
                        row["checks"]["total_oom_kills"] >= logs[-1]["kills"],
                        "missing final counter",
                    )
                if row["passed"] and name == TASK:
                    require(
                        row["checks"].get("original_files") and row["checks"].get("full_summary"),
                        "invalid batch pass",
                    )
                if live:
                    evidence = [
                        o["content"]
                        for step in steps
                        for o in step.get("observation", {}).get("results", [])
                    ]
                    live_evidence.append(
                        {
                            "round": round_no + 1,
                            "arm": arm,
                            "passed": row["passed"],
                            "status": row["status"],
                            "kills_observed": row["checks"].get(
                                "total_oom_kills", logs[-1]["kills"]
                            ),
                            "notices": sum(t.endswith(NOTICE) for t in evidence),
                        }
                    )
                    continue
                commands.append(
                    [call["arguments"] for step in steps for call in step.get("tool_calls", [])]
                )
                require(row["status"] == "finished" and row["passed"], "control failed")
                if name != TASK:
                    require(len(logs) == len(CONTROLS[name]) + 1, "missing control observation")
                clean = []
                for i, (before, after) in enumerate(itertools.pairwise(logs)):
                    step = steps[i + 1]
                    (result,) = step["observation"]["results"]
                    text = result["content"]
                    delta = after["kills"] - before["kills"]
                    if name != TASK:
                        cmd, timeout, count, status = CONTROLS[name][i]
                        (call,) = step["tool_calls"]
                        require(
                            call["arguments"] == {"command": cmd, "timeout_s": timeout},
                            "different control command",
                        )
                        require(
                            delta == count and text.splitlines()[0] == status,
                            f"{name} {arm} command {i + 1}: unexpected status or kill count: {delta} {text[:130]}",
                        )
                    else:
                        require(
                            delta == int(i == 0),
                            "batch fixture must exceed the cap only before repair",
                        )
                    body, notice = check_notice(arm, text, delta)
                    seen[arm]["new_kills"] += delta
                    seen[arm]["reported"] += int(notice)
                    seen[arm]["quiet"] += int(not delta)
                    seen[arm]["false_notices"] += int(notice and not delta)
                    clean.append(body)
                outputs.append(clean)
            require(interfaces[0] == interfaces[1], "prompt or tool definitions changed")
            require(live or commands[0] == commands[1], "mismatched commands")
            require(live or outputs[0] == outputs[1], "shell result differed beyond notice")
    return {
        "live": live,
        "totals": {a: summarize(rows[a]) for a in ARMS},
        "control_observations": None if live else seen,
        "live_evidence": live_evidence,
    }


async def run(work, live):
    fast.docker()
    os.environ["DOCKER_DEFAULT_PLATFORM"] = "linux/arm64"
    active = await fast.command("ps", "--format", "{{.Names}}")
    if active.strip():
        raise SystemExit("Benchmark Docker profile is busy; no trial started.")
    await fast.command("image", "inspect", fast.IMAGE)
    tests = [TASK] if live else [*CONTROLS, TASK]
    for name, seq in CONTROLS.items():
        fast.MOCK[name] = [cmd for cmd, *_ in seq]
    fast.MOCK[TASK] = [
        "bash check.sh",
        """cat >summarize.py <<'END'
def summarize(records):
    n = size = total = 0
    for row in records:
        n += 1
        size += len(row)
        if row: total += row[0]
    return dict(records=n, bytes=size, checksum=total)
END
bash check.sh""",
    ]
    async with httpx.AsyncClient(timeout=fast.DEADLINE, trust_env=False) as client:
        if live:
            response = await client.get(
                "https://router.huggingface.co/v1/models/" + setup_model.MODEL_ID
            )
            response.raise_for_status()
            setup_model.check_route(response.json()["data"])
            print(
                f"{fast.MODEL} · 4 trials, max {4 * fast.CALLS} requests, {fast.OUTPUT} output tokens per request, {fast.DEADLINE}s/trial. No dollar cap."
            )
            manager_agent.provider_key = fast.prompt_token(os.environ.pop("HLB_TOKEN", None))
            if not manager_agent.provider_key:
                raise SystemExit("No trials started.")
        label = "glm" if live else "check"
        root = fast.ROOT / "results" / f"memory-{label}-{uuid.uuid4().hex[:8]}"
        root.mkdir(mode=0o700)
        print(root, flush=True)
        files = [
            *HERE.glob("*.py"),
            *HERE.glob("*.go.in"),
            DIRECT / "local.go",
            *(
                fast.ROOT / f
                for f in (
                    "manager_agent.py",
                    "fast.py",
                    "context_compare.py",
                    "setup_model.py",
                    "fast_tasks.py",
                )
            ),
        ]
        plan = {
            "live": live,
            "cases": tests,
            "arms": {a: fast.digest(work / a / "manager") for a in ARMS},
            "relay": fast.digest(work / "relay"),
            "image": fast.IMAGE,
            "limits": LIMITS,
            "deadline": fast.DEADLINE,
            "limit": fast.CALLS,
            "backend": fast.MODEL if live else "scripted",
            "max_output": fast.OUTPUT,
            "model": fast.MODEL,
            "effort": fast.EFFORT,
            "files": {str(f.relative_to(fast.ROOT.parent)): fast.digest(f) for f in sorted(files)},
        }
        write(root / "plan.json", plan)
        for n in range(2):
            parent = root / str(n + 1)
            for arm in ARMS:
                (parent / arm).mkdir(parents=True)
            for i, name in enumerate(tests):
                for arm in ARMS if (n + i) % 2 == 0 else ARMS[::-1]:
                    require(
                        fast.digest(work / arm / "manager") == plan["arms"][arm]
                        and fast.digest(work / arm / "relay") == plan["relay"],
                        "binary mismatch",
                    )
                    print(n + 1, arm, end=" ", flush=True)
                    await fast.trial(
                        name,
                        {"mock": not live, "build": plan["arms"][arm]},
                        parent / arm,
                        work / arm,
                        client,
                    )
        result = audit(root)
        write(root / "audit.json", result)
        print(json.dumps(result, indent=2))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--live", action="store_true")
    mode.add_argument("--audit", type=Path)
    mode.add_argument("--build-only", action="store_true")
    args = parser.parse_args()
    register()
    if args.audit:
        print(json.dumps(audit(args.audit), indent=2))
        return
    os.umask(0o077)
    cache = fast.ROOT / ".cache"
    cache.mkdir(exist_ok=True)
    with (cache / "fast.lock").open("a") as lock, tempfile.TemporaryDirectory(dir=cache) as tmp:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        work = Path(tmp)
        build(work)
        if args.build_only:
            return
        with (
            patch.object(fast, "LIMITS", LIMITS),
            patch.object(fast, "verify", grade),
            patch.object(manager_agent, "Meter", MemoryMeter),
        ):
            try:
                asyncio.run(run(work, args.live))
            finally:
                manager_agent.provider_key = None


if __name__ == "__main__":
    main()
