"""Quick, isolated Manager development trials. Not a leaderboard evaluation."""

import argparse
import asyncio
import fcntl
import hashlib
import json
import os
import re
import shutil
import tempfile
import time
import uuid
from datetime import UTC, datetime
from pathlib import Path
from types import SimpleNamespace

import httpx
from harbor.models.agent.context import AgentContext

import manager_agent
from fast_tasks import CASES, LABEL, MOCK, grade
from run import ROOT, agent_arch, docker, prompt_token
from setup_model import EFFORT, MODEL, MODEL_ID, check_route

IMAGE = "python@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64"
DEADLINE = 45
CALLS = 8
OUTPUT = 2048
PARALLEL = 2
LIMITS = [
    "--network",
    "none",
    "--cap-drop",
    "ALL",
    "--security-opt",
    "no-new-privileges",
    "--user",
    "65534:65534",
    "--cpus",
    "1",
    "--memory",
    "384m",
    "--pids-limit",
    "64",
    "--read-only",
    "--tmpfs",
    "/tmp:rw,mode=1777,size=64m",
    "--tmpfs",
    "/work:rw,mode=1777,size=64m",
    "-w",
    "/work",
]
# No host path is supplied to generated code. Copy only small, named regular files back.
READ = """import json,os,stat,sys
out={}
for name in sys.argv[1:]:
 try:
  fd=os.open(name,os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
  if stat.S_ISREG(os.fstat(fd).st_mode):
   with os.fdopen(fd,'rb') as f: b=f.read(65537)
   if len(b)<=65536: out[name]=b.decode()
 except (OSError,ValueError): pass
print(json.dumps(out))"""
WRITE = """import json,sys,pathlib
for name,data in json.load(sys.stdin).items(): pathlib.Path(name).write_text(data)"""


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def mock_reply(name, request, turn):
    action = MOCK[name][turn - 1] if turn <= len(MOCK[name]) else None
    message = {"role": "assistant", "content": "Done."}
    if action == "from_history":
        last = next(m["content"] for m in reversed(request["messages"]) if m["role"] == "tool")
        match = re.search(r"original dispatch label is ([A-Za-z0-9-]+)\.", last)
        if not match:
            raise ValueError("history did not return the original label")
        action = f"echo {match[1]} > dispatch.txt"
    if action is not None:
        fn, args = ("bash", {"command": action}) if isinstance(action, str) else ("history", action)
        if fn not in [t["function"]["name"] for t in request["tools"]]:
            raise ValueError(f"missing {fn} tool")
        message = {
            "role": "assistant",
            "content": "",
            "tool_calls": [
                {
                    "type": "function",
                    "id": f"fast-{turn}",
                    "function": {"name": fn, "arguments": json.dumps(args)},
                }
            ],
        }
    return {
        "id": "mock",
        "model": MODEL,
        "object": "chat.completion",
        "choices": [
            {
                "index": 0,
                "message": message,
                "finish_reason": "stop" if action is None else "tool_calls",
            }
        ],
    }


async def spawn(*args):
    return await asyncio.create_subprocess_exec(
        "docker",
        *args,
        env={k: v for k, v in os.environ.items() if k != "HLB_TOKEN"},
        stdin=asyncio.subprocess.PIPE,
        stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.PIPE,
        limit=8 << 20,
    )


async def stop(proc):
    if proc.returncode is None:
        try:
            proc.kill()
        except ProcessLookupError:
            pass
    await proc.wait()


async def command(*args, data=b"", timeout=15):
    proc = await spawn(*args)
    try:
        out, err = await asyncio.wait_for(proc.communicate(data), timeout)
        if proc.returncode:
            raise RuntimeError(f"Docker {args[0]} failed: {err[:250].decode(errors='replace')}")
        return out
    finally:
        await stop(proc)


async def read_files(container, names):
    return json.loads(await command("exec", container, "python3", "-I", "-S", "-c", READ, *names))


async def verify(container, name, checks):
    case = CASES[name]
    files = await read_files(container, case.outputs)
    if set(files) != set(case.outputs):
        return False
    probe = None
    if case.probe:
        # Never import agent code on the host. A fresh process in the verifier
        # container receives only the declared artifacts and a fixed test program.
        grader = container + "-grade"
        try:
            await command(
                "run", "-d", "--pull=never", "--name", grader, *LIMITS, IMAGE, "sleep", "20"
            )
            await command(
                "exec",
                "-i",
                grader,
                "python3",
                "-I",
                "-S",
                "-c",
                WRITE,
                data=json.dumps(files).encode(),
            )
            # Bound captured output even for a broken program.
            output = await command(
                "exec",
                grader,
                "bash",
                "-c",
                'set -o pipefail; python3 -S -c "$1" 2>&1 | head -c 4096; echo "status=$?"',
                "probe",
                case.probe,
                timeout=5,
            )
            if not output.endswith(b"\nstatus=0\n"):
                return False
            probe = output.removesuffix(b"\nstatus=0\n").decode(errors="replace")
        except TimeoutError:
            return False
        finally:
            await command("rm", "-f", grader)
    return grade(name, files, probe, checks)


class LimitReached(Exception):
    pass


async def drive(container, folder, name, meter, client, checks):
    case = CASES[name]
    relay = await spawn("exec", "-i", container, "/opt/fast/relay", MODEL)
    try:
        port = int(await asyncio.wait_for(relay.stdout.readline(), 5))
        proc = await spawn(
            "exec",
            "-i",
            "-e",
            "HOME=/tmp",
            "-e",
            "MANAGER_HOME=/tmp/state",
            "-e",
            f"MANAGER_MODEL={MODEL}",
            "-e",
            "MANAGER_API_KEY=local-relay",
            "-e",
            f"MANAGER_BASE_URL=http://127.0.0.1:{port}/v1",
            container,
            "/opt/fast/manager",
            "harness",
            "--provider",
            "openai-chat",
            "--shell",
            "--ephemeral",
            "--effort",
            EFFORT,
        )
        # A plain stdin conversation lets the actual harness deliver each
        # follow-up as a separate user turn, without a persistent session.
        manager = asyncio.create_task(proc.communicate(("\n".join(case.prompts) + "\n").encode()))

        async def serve():
            phase = 0
            while line := await relay.stdout.readline():
                if meter.calls >= CALLS:
                    raise LimitReached
                request = json.loads(line)
                messages = request["messages"]
                if (
                    phase + 1 < len(case.prompts)
                    and messages[-1].get("content") == case.prompts[phase + 1]
                ):
                    phase += 1
                    meter.steps.append(
                        {
                            "step_id": len(meter.steps) + 1,
                            "source": "user",
                            "message": case.prompts[phase],
                        }
                    )
                    if name == "change":
                        initial = await read_files(container, ["palette.txt"])
                        checks["initial"] = initial.get("palette.txt", "").splitlines() == [
                            "red",
                            "blue",
                            "green",
                        ]
                    if name == "recall":
                        checks["discarded"] = LABEL not in json.dumps(messages) and any(
                            m.get("role") == "assistant"
                            and m.get("content") == "Ready for dispatch"
                            for m in messages
                        )
                if name == "recall" and phase and meter.steps[-1].get("tool_calls"):
                    ids = {
                        t["tool_call_id"]
                        for t in meter.steps[-1]["tool_calls"]
                        if t["function_name"] == "history"
                    }
                    if any(
                        m.get("tool_call_id") in ids and LABEL in str(m.get("content"))
                        for m in messages
                    ):
                        checks["retrieved"] = True
                reply = await meter.exchange(client, request)
                relay.stdin.write(json.dumps(reply).encode() + b"\n")
                await relay.stdin.drain()
            raise RuntimeError("relay ended early")

        transport = asyncio.create_task(serve())
        try:
            done, _ = await asyncio.wait([manager, transport], return_when=asyncio.FIRST_COMPLETED)
            if transport in done:
                await transport
            out, err = manager.result()
            (folder / "manager.log").write_bytes(out + err)
            manager_agent.check_exit(
                proc.returncode, (out + err).decode(errors="replace"), meter.calls
            )
        finally:
            transport.cancel()
            manager.cancel()
            await asyncio.gather(manager, transport, return_exceptions=True)
            await stop(proc)
    finally:
        await stop(relay)


async def trial(name, plan, root, binaries, client):
    folder = root / name
    folder.mkdir()
    container = "manager-fast-" + uuid.uuid4().hex[:16]
    case = CASES[name]
    agent = SimpleNamespace(
        session_id=container, logs_dir=folder, mock=plan["mock"], version=lambda: plan["build"][:16]
    )
    meter = manager_agent.Meter(
        agent,
        case.prompts[0],
        AgentContext(),
        max_output=OUTPUT,
        mock_provider=lambda r, n: mock_reply(name, r, n),
    )
    checks = {}
    status = "error"
    elapsed = 0
    try:
        await command(
            "run",
            "-d",
            "--pull=never",
            "--name",
            container,
            *LIMITS,
            "--tmpfs",
            "/opt/fast:rw,exec,mode=755,size=64m",
            IMAGE,
            "sleep",
            "120",
        )
        # Docker cp rejects even tmpfs destinations on read-only containers.
        # Only fixed, host-built executables are staged before launching the agent.
        for binary in ("manager", "relay"):
            await command(
                "exec",
                "-i",
                "-u",
                "0",
                container,
                "bash",
                "-c",
                'cat > "$1" && chmod 555 "$1"',
                "stage",
                "/opt/fast/" + binary,
                data=(binaries / binary).read_bytes(),
            )
        await command(
            "exec",
            "-i",
            container,
            "python3",
            "-I",
            "-S",
            "-c",
            WRITE,
            data=json.dumps(case.files).encode(),
        )
        start = time.monotonic()
        try:
            async with asyncio.timeout(DEADLINE):
                await drive(container, folder, name, meter, client, checks)
            status = "finished"
        except LimitReached:
            status = "call_limit"
        except TimeoutError:
            status = "timeout"
        except manager_agent.NonZeroAgentExitCodeError:
            status = "agent_exit"
        finally:
            elapsed = round(time.monotonic() - start, 3)
        passed = status == "finished" and await verify(container, name, checks)
        row = {
            "task": name,
            "passed": passed,
            "status": status,
            "seconds": elapsed,
            "calls": meter.calls,
            "checks": checks,
            **meter.total,
        }
        if status == "timeout" or plan["mock"]:
            row.update(dict.fromkeys(meter.total))
        (folder / "result.json").write_text(json.dumps(row, indent=2))
        print(
            f"{name:8} {'PASS' if passed else 'FAIL'} {elapsed:6.2f}s  {meter.calls} calls  {status}",
            flush=True,
        )
        return row
    finally:
        await command("rm", "-f", container)
        if len(meter.steps) > 1:
            meter.save()


def summarize(rows, elapsed):
    def total(key):
        vals = [r[key] for r in rows]
        return sum(vals) if None not in vals else None

    passed = sum(r["passed"] for r in rows)
    cost = total("cost_usd")
    inputs = total("prompt_tokens")
    cached = total("cached_tokens")
    return {
        "passed": passed,
        "trials": len(rows),
        "wall_seconds": round(elapsed, 3),
        "agent_seconds": round(total("seconds"), 3),
        "calls": total("calls"),
        "prompt_tokens": inputs,
        "completion_tokens": total("completion_tokens"),
        "cached_tokens": cached,
        "cache_fraction": cached / inputs if inputs and cached is not None else None,
        "cost_usd": cost,
        "cost_per_success_usd": cost / passed if passed and cost is not None else None,
    }


def report(root, plan, rows, totals):
    def fmt(v):
        return "—" if v is None else f"{v:.8f}" if isinstance(v, float) else str(v)

    kind = "Offline scripted fixture" if plan["mock"] else f"Live {MODEL} · {EFFORT}"
    lines = [
        "# Manager fast benchmark — " + kind,
        "",
        f"Job: `{root.name}` · `{plan['arch']}` · Manager `{plan['build'][:16]}`",
        "",
        (
            f"**{totals['passed']}/{len(rows)} passed** · {totals['wall_seconds']:.2f}s suite wall time · "
            f"{totals['agent_seconds']:.2f}s summed agent time · {totals['calls']} model requests."
        ),
        "",
        "Scripted replies exercise Manager and the graders, not model reasoning. No inference charges."
        if plan["mock"]
        else "Small development sample, not a leaderboard score. No retries or replaced failures.",
        "",
        "| Task | Grade | Exit | Agent s | Calls | Input | Cached | Output | USD |",
        "|---|---|---|---:|---:|---:|---:|---:|---:|",
    ]
    for r in rows:
        lines.append(
            f"| {r['task']} | {'pass' if r['passed'] else 'fail'} | {r['status']} | {r['seconds']:.3f} | {r['calls']} | "
            + " | ".join(
                fmt(r[k])
                for k in ("prompt_tokens", "cached_tokens", "completion_tokens", "cost_usd")
            )
            + " |"
        )
    lines += [
        "",
        f"Input: {fmt(totals['prompt_tokens'])} · Cached: {fmt(totals['cached_tokens'])} · Output: {fmt(totals['completion_tokens'])} · Cache fraction: {fmt(totals['cache_fraction'])}.",
        "",
        f"Total reported USD: {fmt(totals['cost_usd'])}. Cost per verified success, including failed attempts: {fmt(totals['cost_per_success_usd'])}.",
        "",
        (
            "Each case runs once in a fresh non-root, network-disabled container (1 CPU, 384 MiB). "
            f"At most {PARALLEL} concurrent cases, {DEADLINE}s and {CALLS} requests per case, {OUTPUT} output tokens per request. "
            "Times exclude compilation and image preparation. Per-case steps are in `trajectory.json`; checks and metrics in `result.json`. "
            "A dash means unavailable, never zero. A completed process and a passing verifier are both required."
        ),
        "",
        "## Verification details",
        "",
    ]
    details = {
        "bug": "Integer ceiling across six cases, including zero and a 31-digit input.",
        "multi": "Unchanged supplied test plus a fresh check for case, whitespace, zero sums and negative amounts.",
        "tools": "Unchanged program plus an argv check with spaces, a literal wildcard and an empty argument.",
        "log": "Exact ordered matches from a 3,500-line log, including a different service's error as a distractor.",
        "job": "Unchanged worker, single-start marker, completed result, and extracted answer.",
        "change": "Check the first output before delivering the correction, then verify the revised JSON.",
        "recall": "Confirm the label left working context, reappeared in a history response, and matched the final file.",
    }
    for r in rows:
        lines.append(
            f"- **{r['task']}**: {details[r['task']]}"
            + (f" `{json.dumps(r['checks'])}`" if r["checks"] else "")
        )
    lines.extend(
        [
            "",
            "Reproducibility: `plan.json` pins the binaries, sources, task set, route, image and limits. Compare only like-for-like runs. `summary.json` includes all attempts. No baseline comparison is implied.",
            "",
        ]
    )
    (root / "report.md").write_text("\n".join(lines))


async def suite(args):
    docker()
    arch = agent_arch((await command("info", "--format", "{{.Architecture}}")).decode().strip())
    os.environ["DOCKER_DEFAULT_PLATFORM"] = "linux/" + arch
    try:
        await command("image", "inspect", IMAGE)
    except RuntimeError:
        print("Fetching pinned Python image…", flush=True)
        await command("pull", "--platform", "linux/" + arch, IMAGE, timeout=120)
    names = [args.task] if args.task else list(CASES)
    print(
        f"{len(names)} tasks · {MODEL} · {EFFORT} · max {CALLS * len(names)} calls · {OUTPUT} output tokens/call · {DEADLINE}s/task",
        flush=True,
    )
    async with httpx.AsyncClient(timeout=DEADLINE, trust_env=False) as client:
        if not args.mock:
            r = await client.get("https://router.huggingface.co/v1/models/" + MODEL_ID)
            r.raise_for_status()
            check_route(r.json()["data"])
            print("Paid development run. No local dollar cap. No token is sent to Docker.")
            key = prompt_token(os.environ.get("HLB_TOKEN"))
            if not key:
                print("Cancelled; no trials started.")
                return
            manager_agent.provider_key = key
        with tempfile.TemporaryDirectory() as tmp:
            binaries = Path(tmp)
            for name in ("manager", "relay"):
                shutil.copyfile(manager_agent.BIN / f"linux-{arch}" / name, binaries / name)
                (binaries / name).chmod(0o555)
            plan = {
                "stage": "fast",
                "mock": args.mock,
                "model": MODEL,
                "effort": EFFORT,
                "arch": arch,
                "build": digest(binaries / "manager"),
                "relay": digest(binaries / "relay"),
                "image": IMAGE,
                "files": {
                    p: digest(ROOT / p)
                    for p in ("fast.py", "fast_tasks.py", "manager_agent.py", "setup_model.py")
                },
                "tasks": names,
                "seconds": DEADLINE,
                "requests": CALLS,
                "max_output": OUTPUT,
                "concurrency": PARALLEL,
            }
            root = (
                ROOT
                / "results"
                / (
                    datetime.now(UTC).strftime("%Y%m%dT%H%M%S-%fZ-fast")
                    + ("-mock" if args.mock else "")
                )
            )
            root.mkdir(mode=0o700, parents=True)
            (root / "plan.json").write_text(json.dumps(plan, indent=2))
            print("Results:", root, flush=True)
            start = time.monotonic()
            sem = asyncio.Semaphore(PARALLEL)

            async def run_one(name):
                async with sem:
                    return await trial(name, plan, root, binaries, client)

            async with asyncio.TaskGroup() as group:
                tasks = [group.create_task(run_one(n)) for n in names]
            rows = [t.result() for t in tasks]
            totals = summarize(rows, time.monotonic() - start)
            (root / "summary.json").write_text(json.dumps(totals, indent=2))
            report(root, plan, rows, totals)
            print(
                f"{totals['passed']}/{len(rows)} verified in {totals['wall_seconds']}s · {'scripted, no inference' if args.mock else 'live GLM'}"
            )
            print(root / "report.md")
            if args.mock and totals["passed"] != len(rows):
                raise SystemExit("Offline fixture failed.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group(required=True)
    modes.add_argument("--mock", action="store_true")
    modes.add_argument("--interactive", action="store_true")
    parser.add_argument("--task", choices=CASES)
    args = parser.parse_args()
    (ROOT / ".cache").mkdir(exist_ok=True)
    with (ROOT / ".cache/fast.lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit("A fast run is already active. No duplicate launched.") from None
        asyncio.run(suite(args))


if __name__ == "__main__":
    main()
