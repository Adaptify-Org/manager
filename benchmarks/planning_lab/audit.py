"""Check saved trial records. Optional post-hoc first WRITE grading in fresh containers."""

import argparse
import asyncio
import fcntl
import json
import os
from pathlib import Path

import fast
from goldfish_lab.sandbox import measure
from planning_lab.evaluate import (
    ARMS,
    BRIEF,
    FORMAT,
    MODEL,
    OPTION,
    TASKS,
    action,
    handoff,
    summary,
    task_prompt,
)


def require(value, label):
    if not value:
        raise ValueError(label)


def audit(root):
    def read(rel):
        return json.loads((root / rel).read_text())

    plan = read("plan.json")
    rows = []
    drafts = {}
    details = {}
    require(plan["stage"] == "planning-lab" and plan["model"] in ("scripted", MODEL), "model")
    require(
        plan["order"] == [[n, a] for i, n in enumerate(TASKS) for a in ARMS[i:] + ARMS[:i]], "order"
    )
    require(len(list(root.glob("*/*/result.json"))) == len(plan["order"]), "coverage")
    for key, digest in plan["sources"].items():
        require(fast.digest(fast.ROOT / key) == digest, "changed source: " + key)
    for task, arm in plan["order"]:
        folder = Path(task) / arm
        case = TASKS[task]
        row = read(folder / "result.json")
        rows.append(row)
        require((row["task"], row["arm"]) == (task, arm), "trial identity")
        calls = read(folder / "decisions.json")
        files = read(folder / "submitted.json")
        require(0 < len(calls) == row["calls"] <= plan["decisions"], "budget")
        board = ""
        acts = []
        first = None
        truncated = False
        initial = None
        for i, rec in enumerate(calls, 1):
            inp = read(folder / f"input-{i}.json")
            req = inp["request"]
            role = rec["role"]
            require(rec["call"] == i, "call order")
            if plan["model"] == MODEL and "raw" in rec:
                require(list(rec["usage"]) == [MODEL] and rec["turns"] == 1, "model usage")
            preplan = i == 1 and arm in ("independent", "required")
            require(
                role == ("goldfish" if arm == "independent" else "author-plan")
                if preplan
                else role == "author",
                "planner identity",
            )
            if role == "goldfish":
                require(
                    req == {"messages": [{"role": "user", "content": json.dumps(handoff(case))}]},
                    "independent input",
                )
            elif initial is None:
                initial = req["messages"]
                require(initial[-1]["content"] == task_prompt(case), "author objective")
            if preplan:
                require(inp["system"] == BRIEF, "planning prompt")
                text = rec.get("raw", "").strip()
                board = text[:600]
                truncated = len(text) > 600
                continue
            require(
                inp["system"] == FORMAT + (OPTION if arm == "whiteboard" else ""), "author format"
            )
            require(req.get("approach", {}).get("text", "") == board, "lost or invented plan")
            if "raw" not in rec:
                continue
            try:
                label, body = action(rec["raw"], arm == "whiteboard")
            except ValueError:
                require(row["status"] == "ValueError", "malformed action")
                continue
            if label == "PLAN":
                board = body
                continue
            if label == "WRITE" and first is None:
                first = i
                if i < len(calls):
                    next_req = read(folder / f"input-{i + 1}.json")["request"]
                    seen = any(
                        m.get("tool_call_id") == f"plan-{i}" and m["role"] == "tool"
                        for m in next_req["messages"]
                    )
                    if seen and not acts:
                        drafts[str(folder)] = body + "\n"
            acts.append(label)
        require(acts == row["actions"] and bool(board) == row["planned"], "actions")
        valid = (
            files.get("check.py") == case.smoke
            and row["probe"]["exit"] == row["smoke"]["exit"] == 0
        )
        require(
            row["artifact"] == valid and row["passed"] == (valid and row["status"] == "finished"),
            "incorrect grade",
        )
        details[str(folder)] = {
            "first_write_call": first,
            "plan_clipped": truncated,
            "actions": acts,
            "passed": row["passed"],
            "peak_mib": round(row["probe"]["peak_bytes"] / 2**20, 2),
        }
    require(read("summary.json") == summary(rows), "summary")
    return details, drafts


async def grade(details, drafts):
    fast.docker()
    arch = fast.agent_arch(
        (await fast.command("info", "--format", "{{.Architecture}}")).decode().strip()
    )
    os.environ["DOCKER_DEFAULT_PLATFORM"] = "linux/" + arch
    if (await fast.command("ps", "-q")).strip():
        raise SystemExit("Docker busy")
    for name, code in drafts.items():
        case = TASKS[name.split("/")[0]]
        first = await measure(code, case.probe)
        smoke = await measure(code, case.smoke)
        details[name].update(
            first_probe=first, first_smoke=smoke, first_passed=first["exit"] == smoke["exit"] == 0
        )


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("job", type=Path)
    p.add_argument("--first", action="store_true")
    args = p.parse_args()
    details, drafts = audit(args.job)
    if args.first:
        with (fast.ROOT / ".cache/fast.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            asyncio.run(grade(details, drafts))
    target = args.job / ("first-drafts.json" if args.first else "audit.json")
    with target.open("x") as out:
        json.dump(details, out, indent=2)
    print(target)
