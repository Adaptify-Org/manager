"""Audit two matched context-lab rounds. No inference and no edits to results."""

import argparse
import json
from math import isclose
from pathlib import Path
from statistics import median


def variants(plan):
    if plan.get("output_recovery"):
        return ("compact", "saved")
    if plan.get("output_preview"):
        return ("standard", "compact")
    return ("exact", "related") if "search_sources" in plan else ("base", "unified")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def matched(first, second):
    require(first.get("paired_id") and first.get("stage") == "context-lab", "not a paired run")
    require(list(first["arms"]) == list(variants(first)), "wrong variants")
    require(first["round"] == 1 and first["rounds"] == 2, "expected first round")
    require(dict(first, round=2) == second, "different plans, order, or pair IDs")
    require(len(set(first["tasks"])) == len(first["tasks"]) > 0, "missing or duplicate tasks")


def native_trial(folder, plan, row):
    path = folder / "trajectory.json"
    steps = json.loads(path.read_text())["steps"] if path.exists() else []
    records = [s for s in steps if s["source"] == "agent"]
    require(len(records) == row["calls"] <= plan["limit"], f"wrong native call count: {folder}")
    require(
        not row["passed"] or (records and row["status"] == "finished"), f"invalid pass: {folder}"
    )
    for step in records:
        require(
            step["model_name"] == plan["model"] and step["reasoning_effort"] == plan["effort"],
            f"wrong native model: {folder}",
        )
    if row["status"] != "timeout" and plan["backend"] != "scripted":
        require(plan["backend"] == plan["model"], "wrong provider")
        for key in ("prompt_tokens", "cached_tokens", "completion_tokens", "cost_usd"):
            vals = [step.get("metrics", {}).get(key) for step in records]
            expected = None if None in vals else sum(vals)
            require(
                expected == row[key]
                or (expected is not None and row[key] is not None and isclose(expected, row[key])),
                f"usage mismatch {key}: {folder}",
            )
    return dict(row, malformed=False, native_chat=True)


def trial(folder, plan):
    row = json.loads((folder / "result.json").read_text())
    require(row["task"] == folder.name, f"mislabeled trial {folder}")
    if plan.get("transport") == "native-chat":
        return native_trial(folder, plan, row)
    decisions = folder / "decisions.jsonl"
    records = (
        [json.loads(v) for v in decisions.read_text().splitlines()] if decisions.exists() else []
    )
    require(len(records) == row["calls"] <= plan["limit"], f"wrong call count: {folder}")
    malformed = (folder / "invalid.txt").exists()
    if row["passed"]:
        require(
            row["status"] == "finished" and not malformed and records, f"invalid pass: {folder}"
        )
    if plan["backend"] != "scripted":
        usage = []
        for record in records:
            require(set(record["usage"]) == {plan["backend"]}, f"wrong model: {folder}")
            usage.append(record["usage"][plan["backend"]])
        if row["status"] != "timeout":
            totals = {
                "prompt_tokens": (
                    "inputTokens",
                    "cacheCreationInputTokens",
                    "cacheReadInputTokens",
                ),
                "cached_tokens": ("cacheReadInputTokens",),
                "completion_tokens": ("outputTokens",),
                "list_usd": ("costUSD",),
            }
            for k, fields in totals.items():
                actual = sum(u[field] for u in usage for field in fields)
                require(isclose(actual, row[k]), f"usage mismatch {k}: {folder}")
    return dict(row, malformed=malformed)


def summarize(rows):
    def total(k):
        values = [r.get(k) for r in rows]
        return None if None in values else sum(values)

    return {
        "passed": total("passed"),
        "trials": len(rows),
        "malformed": total("malformed"),
        "calls": total("calls"),
        "seconds": round(total("seconds"), 3),
        "median_s": round(median(r["seconds"] for r in rows), 4),
        "input": total("prompt_tokens"),
        "output": total("completion_tokens"),
        "cached": total("cached_tokens"),
        "list_usd": total("list_usd"),
        **({"cost_usd": total("cost_usd")} if rows and "native_chat" in rows[0] else {}),
    }


def coding_observations(roots, plan):
    """Measure what entered the model's context, not what it understood."""
    arms = variants(plan)
    notices = {a: 0 for a in arms}
    summary = {a: {} for a in arms}
    short_identical = True
    for root in roots:
        for name in plan["tasks"]:
            by_arm = []
            prompts = []
            for arm in arms:
                path = root / arm / name / "trajectory.json"
                steps = json.loads(path.read_text())["steps"] if path.exists() else []
                prompts.append([s["message"] for s in steps if s["source"] == "user"])
                outputs = [
                    v["content"] for s in steps for v in s.get("observation", {}).get("results", [])
                ]
                by_arm.append(outputs)
                count = sum("[session output:" in text for text in outputs)
                notices[arm] += count
                item = summary[arm].setdefault(
                    name, {"results": 0, "notices": 0, "unavailable": 0, "bytes": 0}
                )
                item["results"] += len(outputs)
                item["notices"] += count
                item["unavailable"] += sum("[full output unavailable:" in v for v in outputs)
                item["bytes"] += sum(len(v.encode()) for v in outputs)
            if plan["backend"] == "scripted":
                require(prompts[0] == prompts[1], "different scripted requests")
                if name != "csv_report":
                    short_identical &= bool(by_arm[0]) and by_arm[0] == by_arm[1]
                else:
                    require(
                        [sum("[session output:" in t for t in values) for values in by_arm]
                        == [0, 2],
                        "expected verbose run before and after repair",
                    )
    return {
        "notices": notices,
        "short_outputs_identical": short_identical if plan["backend"] == "scripted" else None,
        "tasks": summary,
    }


def compare(first, second):
    roots = (first, second)
    plan, other = (json.loads((root / "plan.json").read_text()) for root in roots)
    matched(plan, other)
    arms = variants(plan)
    left, right = arms
    trials = {arm: [] for arm in arms}
    for i, root in enumerate(roots, 1):
        for arm in arms:
            require(
                {d.name for d in (root / arm).iterdir() if d.is_dir()} == set(plan["tasks"]),
                f"wrong task set: {root / arm}",
            )
            for name in plan["tasks"]:
                trials[arm].append(dict(trial(root / arm / name, plan), round=i))
    if plan.get("transport") == "native-chat":
        interfaces = set()
        for root in roots:
            for arm in arms:
                for name in plan["tasks"]:
                    interface = root / arm / name / "interface.json"
                    require(interface.is_file(), f"missing native interface: {interface}")
                    interfaces.add(interface.read_bytes())
        require(len(interfaces) == 1, "native system prompt or tool schemas differ")
    pairs = list(zip(trials[left], trials[right], strict=True))
    return {
        **({"coding": coding_observations(roots, plan)} if plan.get("coding_controls") else {}),
        "pair": plan["paired_id"],
        "model": plan["backend"],
        "runs": [r.name for r in roots],
        "totals": {a: summarize(rows) for a, rows in trials.items()},
        "by_round": {
            str(i): {
                a: summarize([x for x in rows if x["round"] == i]) for a, rows in trials.items()
            }
            for i in [1, 2]
        },
        "common_successes": {
            a: summarize([pair[idx] for pair in pairs if all(r["passed"] for r in pair)])
            for idx, a in enumerate(arms)
            if any(b["passed"] and u["passed"] for b, u in pairs)
        },
        "pairs": {
            key: sum((b["passed"], u["passed"]) == result for b, u in pairs)
            for key, result in [
                ("both", (True, True)),
                (left + "_only", (True, False)),
                (right + "_only", (False, True)),
                ("neither", (False, False)),
            ]
        },
        "tasks": {
            name: {
                a: summarize([x for x in rows if x["task"] == name]) for a, rows in trials.items()
            }
            for name in plan["tasks"]
        },
        "failures": [
            dict(arm=arm, **r) for arm, rows in trials.items() for r in rows if not r["passed"]
        ],
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("first", type=Path)
    parser.add_argument("second", type=Path)
    args = parser.parse_args()
    print(json.dumps(compare(args.first, args.second), indent=2))
