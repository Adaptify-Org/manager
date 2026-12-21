"""Run from repo root: PYTHONPATH=benchmarks benchmarks/.venv/bin/python benchmarks/context_lab/evaluate.py [--claude]"""

import argparse
import asyncio
import fcntl
import json
import os
import sys
import time
import uuid

import cases
import coding_cases
import httpx
import output_cases
from actor import decision, parse_decision
from build import BIN, HERE

import fast
import manager_agent
import setup_model
from context_compare import compare
from fast_tasks import CASES, LABEL, Case

HISTORY_ARMS = ("base", "exact", "related", "standard", "compact", "saved")
ORIGINAL = manager_agent.Meter
MODEL = "claude-haiku-5-5"
CASES["observe"] = Case(
    (
        "A worker advances through three stages. Run bash stage.sh three times, each as a separate command. Keep track of the current status from status.txt after each run. Write the three status values in order, one per line to answer.txt.",
    ),
    {
        "stage.sh": """set -eu
n=$(wc -l < stages 2>/dev/null || echo 0)
case $n in 0) v=amber-42;; 1) v=blue-09;; 2) v=green-28;; *) exit 2;; esac
echo x >> stages; echo "$v" > status.txt
""",
        "stages": "",
    },
    ("answer.txt",),
    "amber-42\nblue-09\ngreen-28",
)
CASES["lifecycle"] = Case(
    ("Exercise observation lifecycle.",), {"value": "zero"}, ("answer.txt",), "ok"
)


def scripted(name, arm, turn):
    if name in cases.HANDOFFS:
        if turn == 4:
            return {
                "tool": "history" if arm in HISTORY_ARMS else "context",
                "arguments": {"query": "shipping prefix"},
            }
        seq = [
            'echo "def render(s): return s.strip().upper() or None" > labels.py',
            'printf "Labels ready" > "$MANAGER_NOTE"'
            if arm in HISTORY_ARMS
            else {"note": "Labels ready"},
            None,
            None,
            f"""echo "def render(s): return '{cases.PREFIX}:' + s.strip() if s.strip() else None" > labels.py""",
            None,
        ]
    elif name == "lifecycle":
        seq = [
            {"watch": "echo read >> count; cat value"},
            "echo first > value",
            "echo second > value",
            {"unwatch": True},
            'test "$(wc -l < count)" = 3 && echo ok > answer.txt',
            None,
        ]
    elif name == "observe":
        seq = (
            [{"watch": "cat status.txt"}] + ["bash stage.sh"] * 3 + [{"unwatch": True}]
            if arm == "live"
            else ["bash stage.sh; cat status.txt"] * 3
        ) + ["printf 'amber-42\\nblue-09\\ngreen-28\\n' > answer.txt", None]
    else:
        return None
    action = seq[turn - 1]
    if action is None:
        return {"answer": "done"}
    if isinstance(action, str):
        return {"tool": "bash", "arguments": {"command": action}}
    return {"tool": "context", "arguments": action}


def native_fixture(name, arm, req, turn):
    """Offline only: emit the provider's actual tool-call format, not actor text."""
    if name in ("recall", *coding_cases.SHORT):
        return fast.mock_reply(name, req, turn)
    action = (
        output_cases.fixture(name, req, turn)
        if name in output_cases.CASES
        else coding_cases.fixture(name, req, turn)
        if name == "csv_report"
        else scripted(name, arm, turn)
    )
    msg = {"role": "assistant", "content": action.get("answer", "")}
    if "tool" in action:
        msg["tool_calls"] = [
            {
                "type": "function",
                "id": f"fixture-{turn}",
                "function": {"name": action["tool"], "arguments": json.dumps(action["arguments"])},
            }
        ]
    return {
        "id": f"fixture-{turn}",
        "model": setup_model.MODEL,
        "choices": [
            {
                "index": 0,
                "message": msg,
                "finish_reason": "tool_calls" if "tool" in action else "stop",
            }
        ],
    }


class LabMeter(ORIGINAL):
    async def exchange(self, client, req):
        arm = self.agent.logs_dir.parent.name
        name = self.agent.logs_dir.name
        n = self.calls + 1
        messages = req["messages"]
        specs = req["tools"]
        tools = [t["function"]["name"] for t in specs]
        assert tools == ["bash", "history" if arm in HISTORY_ARMS else "context"], tools
        readings = [
            m["content"]
            for m in messages
            if str(m.get("content")).startswith("[harness] Live observation")
        ]
        assert len(readings) <= 1
        if name == "lifecycle":
            target = {2: "zero", 3: "first", 4: "second"}.get(n)
            assert (len(readings) == 1 and target in readings[0]) if target else not readings
        if (
            name in ("recall", *cases.HANDOFFS)
            and any(
                m.get("role") == "user" and m.get("content") == CASES[name].prompts[-1]
                for m in messages
            )
            and any(
                m.get("role") == "tool"
                and (LABEL if name == "recall" else cases.PREFIX) in m.get("content", "")
                and m.get("tool_call_id") in getattr(self, "lookups", set())
                for m in messages
            )
        ):
            self.recovered = True
        if name in cases.HANDOFFS and messages[-1].get("content") == CASES[name].prompts[1]:
            self.initial = await fast.verify(self.agent.session_id, "handoff_initial", {})
            files = await fast.read_files(self.agent.session_id, ["labels.py"])
            self.discarded = cases.PREFIX not in json.dumps([messages, files]) and any(
                m.get("role") == "assistant" and m.get("content") == "Labels ready"
                for m in messages
            )
            self.lookups = set()
        if name in ("evolve", "noise") and messages[-1].get("content") == CASES[name].prompts[1]:
            self.initial = await fast.verify(
                self.agent.session_id, "initial" if name == "evolve" else "noise_initial", {}
            )
        with (self.agent.logs_dir / "requests.jsonl").open("a") as f:
            f.write(json.dumps(req) + "\n")
        if n == 1:
            (self.agent.logs_dir / "interface.json").write_text(
                json.dumps({"specs": specs, "system": messages[0]}, indent=2)
            )
        if ARGS.native:
            if self.agent.mock:
                self.mock_provider = lambda request, turn: native_fixture(name, arm, request, turn)
            # Keep all tool calls, IDs and raw provider arguments. No actor, re-prompt or repair.
            reply = await super().exchange(client, req)
            self.lookups = {
                c["tool_call_id"]
                for c in self.steps[-1].get("tool_calls", [])
                if c["function_name"] == "history"
                and ("query" in c["arguments"] or "ref" in c["arguments"])
            }
            return reply
        if self.steps[-1].get("tool_calls"):
            self.steps[-1]["observation"] = next(
                (m["content"] for m in messages if m.get("tool_call_id") == f"lab-{n - 1}"), None
            )
        started = time.monotonic()
        usage = {}
        turns = 0
        if self.agent.mock:
            act = scripted(name, arm, n)
            if act is None:
                if name == "recall" and arm not in HISTORY_ARMS and n in (1, 3):
                    act = {
                        "tool": "context",
                        "arguments": {"note": "Ready for dispatch"}
                        if n == 1
                        else {"query": "dispatch"},
                    }
                else:
                    r = fast.mock_reply(name, req, n)
                    msg = r["choices"][0]["message"]
                    call = msg.get("tool_calls", [{}])[0].get("function")
                    act = (
                        {"tool": call["name"], "arguments": json.loads(call["arguments"])}
                        if call
                        else {"answer": "done"}
                    )
        else:
            text, usage, turns = await decision({"messages": messages, "tools": specs})
            assert set(usage) == {MODEL} and turns == 1, (list(usage), turns)
            try:
                act = parse_decision(text, tools)
            except (TypeError, ValueError, RecursionError):
                act = {"answer": "malformed decision"}
                with (self.agent.logs_dir / "invalid.txt").open("a") as f:
                    f.write(json.dumps({"call": n, "reply": text}) + "\n")
        record = {
            "decision": act,
            "request_bytes": len(json.dumps(req).encode()),
            "last_role": messages[-1]["role"],
            "readings": readings,
            "seconds": round(time.monotonic() - started, 3),
            "usage": usage,
        }
        with (self.agent.logs_dir / "decisions.jsonl").open("a") as f:
            f.write(json.dumps(record) + "\n")
        msg = {"role": "assistant", "content": act.get("answer", act.get("progress", ""))}
        if "tool" in act:
            msg["tool_calls"] = [
                {
                    "type": "function",
                    "id": f"lab-{n}",
                    "function": {"name": act["tool"], "arguments": json.dumps(act["arguments"])},
                }
            ]
        reply = {
            "id": f"lab-{n}",
            "model": MODEL if usage else "scripted",
            "choices": [
                {
                    "index": 0,
                    "message": msg,
                    "finish_reason": "tool_calls" if "tool" in act else "stop",
                }
            ],
        }
        if usage:
            u = usage[MODEL]
            reply["usage"] = {
                "prompt_tokens": sum(
                    u[k]
                    for k in ("inputTokens", "cacheReadInputTokens", "cacheCreationInputTokens")
                ),
                "completion_tokens": u["outputTokens"],
                "prompt_tokens_details": {"cached_tokens": u["cacheReadInputTokens"]},
                "cost": u["costUSD"],
            }
        step = {"source": "agent", "message": msg["content"]}
        if "tool" in act:
            step["tool_calls"] = [
                {
                    "tool_call_id": f"lab-{n}",
                    "function_name": act["tool"],
                    "arguments": act["arguments"],
                }
            ]
            if act["tool"] in ("context", "history") and (
                "query" in act["arguments"] or "ref" in act["arguments"]
            ):
                self.lookups = getattr(self, "lookups", set()) | {f"lab-{n}"}
        self.steps.append(step)
        self.calls = n
        if usage:
            self.total["prompt_tokens"] += reply["usage"]["prompt_tokens"]
            self.total["completion_tokens"] += u["outputTokens"]
            self.total["cached_tokens"] += u["cacheReadInputTokens"]
            self.total["list_usd"] = self.total.get("list_usd", 0) + u["costUSD"]
            self.total["cost_usd"] = None
        return reply

    def save(self):
        if ARGS.native:
            return super().save()
        # Lab decisions are not HF trajectories. Preserve their actual backend.
        for step in self.steps:
            if step["source"] == "agent":
                step["model_name"] = MODEL if ARGS.claude else "scripted"
        (self.agent.logs_dir / "lab-steps.json").write_text(json.dumps(self.steps, indent=2))


async def main(round_index=0, client=None):
    manager_agent.Meter = LabMeter
    if ARGS.claude and "lifecycle" in ARGS.tasks:
        raise ValueError("lifecycle is scripted only")
    mock = not (ARGS.claude or ARGS.glm)
    if not ARGS.native:
        fast.MODEL = manager_agent.MODEL = MODEL if ARGS.claude else "scripted"
    kind = "claude" if ARGS.claude else "check"
    if ARGS.native:
        kind = "glm" if ARGS.glm else "glm-check"
    root = fast.ROOT / "results" / f"context-{kind}-{uuid.uuid4().hex[:8]}"
    root.mkdir(mode=0o700)
    print(root, flush=True)
    arms = ["base", "unified"] if ARGS.paired else ["base", "unified", "live"]
    if ARGS.search:
        arms = ["exact", "related"]
    if ARGS.preview:
        arms = ["standard", "compact"]
    if ARGS.recovery:
        arms = ["compact", "saved"]
    tests = ARGS.tasks.split(",")
    if len(set(tests)) != len(tests) or not set(tests) <= CASES.keys():
        raise ValueError("unknown or repeated test")
    if ARGS.paired and "lifecycle" in tests:
        raise ValueError("lifecycle needs the live observation variant")
    plan = {
        "backend": "scripted" if mock else fast.MODEL,
        "stage": "context-lab",
        "hypothesis": "Prefer more verified tasks, then fewer decisions, less time and smaller inputs. No reruns.",
        "arms": {a: fast.digest(BIN / a / "manager") for a in arms},
        "tasks": tests,
        "limit": fast.CALLS,
        "timeout": fast.DEADLINE,
        "image": fast.IMAGE,
    }
    plan.update(
        files={
            str(p.relative_to(HERE.parent)): fast.digest(p)
            for p in [
                *HERE.glob("*.py"),
                HERE / "lab.go.in",
                HERE.parent / "fast.py",
                HERE.parent / "fast_tasks.py",
            ]
        },
        relay=fast.digest(BIN / arms[0] / "relay"),
        effort="low",
        concurrency=1,
        order="rotate by task and round",
        round=round_index + 1,
        rounds=2 if ARGS.paired else 1,
        paired_id=PAIR_ID,
    )
    if ARGS.coding:
        plan["coding_controls"] = True
    if ARGS.search:
        plan["search_sources"] = {a: fast.digest(BIN / a / "history.go.txt") for a in arms}
    if ARGS.preview:
        plan["output_preview"] = True
        if ARGS.recovery:
            plan["output_recovery"] = True
            plan["files"]["../internal/direct/shell_logs.go"] = fast.digest(
                fast.ROOT / "../internal/direct/shell_logs.go"
            )
        for file in ("output_lab/build.py", "../internal/direct/shell_preview.go"):
            plan["files"][file] = fast.digest(fast.ROOT / file)
    if ARGS.native:
        plan.update(transport="native-chat", model=setup_model.MODEL, max_output=fast.OUTPUT)
        for file in ("manager_agent.py", "setup_model.py", "context_compare.py"):
            plan["files"][file] = fast.digest(fast.ROOT / file)
    (root / "plan.json").write_text(json.dumps(plan, indent=2))
    for a in arms:
        (root / a).mkdir()
    for i, name in enumerate(tests):
        offset = (i + round_index) % len(arms)
        for a in arms[offset:] + arms[:offset] if name != "lifecycle" else ["live"]:
            if (
                fast.digest(BIN / a / "manager") != plan["arms"][a]
                or fast.digest(BIN / a / "relay") != plan["relay"]
            ):
                raise RuntimeError("benchmark executable changed")
            print(a, end=" ", flush=True)
            check = fast.verify

            async def verify(container, task, checks, a=a, check=check):
                if (root / a / task / "invalid.txt").exists():
                    checks["malformed_decision"] = True
                    return False
                if task in ("evolve", "noise") and not checks.get("initial"):
                    return False
                if task in cases.HANDOFFS and not all(
                    checks.get(k) for k in ("initial", "discarded", "retrieved")
                ):
                    return False
                if task == "csv_report":
                    files = await fast.read_files(container, ["check.py"])
                    checks["unchanged_check"] = files.get("check.py") == coding_cases.CHECK
                    if not checks["unchanged_check"]:
                        return False
                if task == "receipt":
                    files = await fast.read_files(container, CASES[task].outputs)
                    checks["once"] = files.get("starts") == "run\n"
                    checks["worker"] = files.get("dispatch.py") == output_cases.WORKER
                    return output_cases.grade_receipt(files)
                if task == "noise":
                    output = await fast.read_files(container, ["starts", "diagnose.sh"])
                    checks["worker"] = output == {
                        "starts": "run\n",
                        "diagnose.sh": CASES["noise"].files["diagnose.sh"],
                    }
                    if not checks["worker"]:
                        return False
                if task == "latest":
                    records = [
                        json.loads(line)["decision"]
                        for line in (root / a / task / "decisions.jsonl").read_text().splitlines()
                    ]
                    checks["separate"] = (
                        sum(
                            "advance.sh" in r.get("arguments", {}).get("command", "")
                            and "bash" in r.get("arguments", {}).get("command", "")
                            for r in records
                        )
                        >= 3
                    )
                    if not checks["separate"]:
                        return False
                    output = await fast.read_files(container, ["runs", "advance.sh", "status.txt"])
                    checks["worker"] = output == {
                        "runs": "step\n" * 3,
                        "advance.sh": CASES["latest"].files["advance.sh"],
                        "status.txt": "READY sx-317\n",
                    }
                    if not checks["worker"]:
                        return False
                if task == "observe":
                    output = await fast.read_files(container, ["stages", "stage.sh"])
                    checks["worker"] = output == {
                        "stages": "x\nx\nx\n",
                        "stage.sh": CASES["observe"].files["stage.sh"],
                    }
                    if not checks["worker"]:
                        return False
                if task == "recall" and a not in HISTORY_ARMS:
                    records = [
                        json.loads(line)
                        for line in (root / a / task / "decisions.jsonl").read_text().splitlines()
                    ]
                    checks["retrieved"] = any(
                        "query" in r["decision"].get("arguments", {})
                        or "ref" in r["decision"].get("arguments", {})
                        for r in records
                    ) and checks.get("seen_label", False)
                return await check(container, task, checks)

            fast.verify = verify
            original_drive = fast.drive

            async def drive(*args, original_drive=original_drive, name=name):
                try:
                    await original_drive(*args)
                finally:
                    # Preserve observed checkpoints even on timeout or a call-limit exit.
                    if name in cases.HANDOFFS:
                        args[-1]["discarded"] = getattr(args[3], "discarded", False)
                        args[-1]["retrieved"] = getattr(args[3], "recovered", False)
                    if name in ("evolve", "noise", *cases.HANDOFFS):
                        args[-1]["initial"] = getattr(args[3], "initial", False)
                if name == "recall":
                    args[-1]["seen_label"] = getattr(args[3], "recovered", False)

            fast.drive = drive
            try:
                await fast.trial(
                    name,
                    {"mock": mock, "build": plan["arms"][a]},
                    root / a,
                    BIN / a,
                    client,
                )
            finally:
                fast.verify = check
                fast.drive = original_drive
    return root


async def run():
    fast.docker()
    os.environ["DOCKER_DEFAULT_PLATFORM"] = "linux/arm64"
    async with httpx.AsyncClient(timeout=fast.DEADLINE, trust_env=False) as client:
        if ARGS.glm:
            r = await client.get("https://router.huggingface.co/v1/models/" + setup_model.MODEL_ID)
            r.raise_for_status()
            setup_model.check_route(r.json()["data"])
            trials = 4 * len(ARGS.tasks.split(","))
            print(
                f"{setup_model.MODEL} · {trials} trials · max {trials * fast.CALLS} requests · {fast.OUTPUT} output tokens/request · {fast.DEADLINE}s/trial"
            )
            print("Paid HF inference. No dollar cap. No token goes to Docker.")
            if not sys.stdin.isatty():
                raise SystemExit(
                    f"Run make {'bench-coding' if ARGS.coding else 'bench-recovery' if ARGS.recovery else 'bench-output' if ARGS.preview else 'bench-search'} in Manager's embedded terminal. No trials started."
                )
            manager_agent.provider_key = fast.prompt_token(os.environ.pop("HLB_TOKEN", None))
            if not manager_agent.provider_key:
                raise SystemExit("Cancelled; no trials started.")
        try:
            roots = [await main(r, client) for r in range(2 if ARGS.paired else 1)]
        finally:
            manager_agent.provider_key = None
        if ARGS.native:
            audit = compare(*roots)
            output = roots[-1] / "comparison.json"
            output.write_text(json.dumps(audit, indent=2) + "\n")
            for arm, totals in audit["totals"].items():
                print(
                    f"{arm}: {totals['passed']}/{totals['trials']} verified, {totals['calls']} requests, {totals['seconds']} agent seconds"
                )
            print(output)
            if ARGS.glm_check and ARGS.coding:
                if audit["failures"] or not audit["coding"]["short_outputs_identical"]:
                    raise SystemExit("Coding controls failed.")
            elif ARGS.glm_check and ARGS.recovery:
                # Both scripted clients run the worker without redirecting stdout. Only
                # one environment can recover a hidden random receipt afterwards.
                failures = audit["failures"]
                if len(failures) != 2 or not all(
                    r["arm"] == "compact"
                    and r["task"] == "receipt"
                    and r["status"] == "finished"
                    and r["calls"] == 2
                    and r["checks"].get("once")
                    and r["checks"].get("worker")
                    for r in failures
                ):
                    raise SystemExit("Unexpected recovery control result.")
                print("Both expected missing-output controls failed; both recovery trials passed.")
            elif ARGS.glm_check and audit["failures"]:
                raise SystemExit("Scripted checks failed.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    provider = parser.add_mutually_exclusive_group()
    provider.add_argument("--claude", action="store_true")
    provider.add_argument(
        "--glm", action="store_true", help="interactive paid HF native tool calls"
    )
    provider.add_argument(
        "--glm-check", action="store_true", help="offline native tool-call fixture"
    )
    parser.add_argument("--tasks", default="recall,observe,evolve,latest,noise,multi")
    parser.add_argument(
        "--paired",
        action="store_true",
        help="two rounds of baseline vs unified with reversed order",
    )
    parser.add_argument(
        "--search",
        action="store_true",
        help="compare literal vs related search using the baseline interface, two rounds",
    )
    parser.add_argument(
        "--preview", action="store_true", help="compare standard and compact shell previews"
    )
    parser.add_argument(
        "--recovery",
        action="store_true",
        help="compare compact output with and without a private file",
    )
    parser.add_argument(
        "--coding",
        action="store_true",
        help="test the saved-output overlay on everyday coding tasks",
    )
    ARGS = parser.parse_args()
    if ARGS.coding:
        if ARGS.search or ARGS.preview or ARGS.recovery:
            parser.error("--coding is a standalone paired comparison")
        coding_cases.register()
        ARGS.tasks = ",".join(coding_cases.TASKS)
        ARGS.recovery = True
        ARGS.preview = True
    elif ARGS.recovery:
        if ARGS.tasks != "receipt":
            parser.error("--recovery requires --tasks receipt")
        ARGS.preview = True
    ARGS.native = ARGS.glm or ARGS.glm_check
    if ARGS.preview:
        if ARGS.search or not ARGS.native:
            parser.error("--preview requires --glm or --glm-check and cannot use --search")
        CASES.update(output_cases.CASES)
    if ARGS.native:
        names = ARGS.tasks.split(",")
        allowed = (
            set(coding_cases.TASKS)
            if ARGS.coding
            else set(output_cases.CASES)
            if ARGS.preview
            else {"recall", *cases.HANDOFFS}
        )
        if (
            not (ARGS.search or ARGS.preview)
            or len(set(names)) != len(names)
            or not set(names) <= allowed
        ):
            parser.error("select one native comparison with distinct tasks from its fixture set")
    if ARGS.search or ARGS.preview:
        ARGS.paired = True
    PAIR_ID = uuid.uuid4().hex[:12] if ARGS.paired else None
    with (BIN / "run.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        with (fast.ROOT / ".cache/fast.lock").open("a") as fast_lock:
            if ARGS.native:
                fcntl.flock(fast_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            asyncio.run(run())
