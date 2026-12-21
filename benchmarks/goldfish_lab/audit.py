"""Audit the four-arm pilot from saved evidence. Never call models or run submissions."""

import argparse
import json
from pathlib import Path

import fast
from goldfish_lab.evaluate import (
    ARMS,
    AUTHOR,
    CASES,
    MODEL,
    TOOL,
    packet,
    reviewer_request,
    triggered,
)


def require(value, label):
    if not value:
        raise ValueError(label)


def audit(root):
    def read(rel):
        return json.loads((root / rel).read_text())

    plan = read("plan.json")
    summary = read("summary.json")
    require(plan["stage"] == "goldfish-lab" and plan["model"] in ("scripted", MODEL), "model")
    require(
        len(plan["order"]) == len(CASES) * len(ARMS) == len(list(root.glob("*/*/result.json"))),
        "coverage",
    )
    require(set(map(tuple, plan["order"])) == {(k, a) for k in CASES for a in ARMS}, "duplicates")
    for key, digest in plan["sources"].items():
        # The older actor had a fixed prompt. Check the original bytes, not a
        # later adapter, if a hash-pinned snapshot was saved with the job.
        source = fast.ROOT / key
        if key == "context_lab/actor.py" and (root / key).is_file():
            source = root / key
        require(fast.digest(source) == digest, "changed source: " + key)
    results = {}
    for arm in ARMS:
        stats = {
            k: 0
            for k in (
                "passed",
                "artifacts_passing",
                "reviews",
                "concerns",
                "calls",
                "invalid",
                "first_valid",
                "review_requests",
                "clean_flags",
                "defects_flagged",
                "repairs",
                "regressions",
                "input",
                "output",
            )
        }
        for task, case in CASES.items():
            base = read(f"{task}/before.json")
            handoff = base["handoff"]
            require(
                handoff == packet(case, handoff["execution"]) and handoff["execution"]["exit"] == 0,
                "handoff",
            )
            good = base["hidden"]["exit"] == 0
            require(good == (case.code == case.reference), "candidate label")
            sub = Path(task) / arm
            row = read(sub / "result.json")
            files = read(sub / "submitted.json")
            calls = read(sub / "decisions.json")
            require(0 < len(calls) == row["calls"] <= plan["decisions"], "budget")
            require(row["task"] == task and row["arm"] == arm, "label")
            requested = calls[0].get("decision", {}).get("tool") == "goldfish"
            require(
                requested == row["requested"] and (not requested or arm == "optional"), "request"
            )
            review = (
                arm == "always"
                or requested
                or (arm == "trigger" and triggered(handoff["execution"]))
            )
            require(
                sum(r["role"] == "reviewer" for r in calls) == int(review) == int(row["reviewed"]),
                "review count",
            )
            for i, r in enumerate(calls, 1):
                req = read(sub / f"input-{i}.json")
                require(r["call"] == i, "call index")
                if "usage" in r:
                    require(set(r["usage"]) == {MODEL} and r["turns"] == 1, "model usage")
                if r["role"] == "reviewer":
                    require(req == reviewer_request(handoff), "review leakage")
                else:
                    require(
                        (TOOL in req["tools"]) == (i == 1 and arm == "optional"), "tool exposure"
                    )
                    if i == 1 or (i == 2 and review and not requested):
                        require(
                            any(
                                m["content"] == AUTHOR + json.dumps(handoff)
                                for m in req["messages"]
                            ),
                            "author packet",
                        )
            artifact = (
                files.get("check.py") == case.smoke
                and row["hidden"]["exit"] == row["smoke"]["exit"] == 0
            )
            require((artifact and row["status"] == "finished") == row["passed"], "grade")
            stats["artifacts_passing"] += artifact
            stats["repairs"] += artifact and not good
            stats["regressions"] += good and not artifact
            stats["passed"] += row["passed"]
            stats["first_valid"] += "decision" in calls[0]
            stats["invalid"] += any("invalid" in r for r in calls)
            stats["reviews"] += review
            stats["review_requests"] += requested
            stats["concerns"] += bool(row["concern"])
            stats["clean_flags"] += bool(row["concern"]) and good
            stats["defects_flagged"] += bool(row["concern"]) and not good
            stats["calls"] += len(calls)
            for key in ("input", "output"):
                stats[key] += row.get(key, 0)
        for key in ("passed", "reviews", "calls", "concerns"):
            require(stats[key] == summary[arm][key], "summary mismatch")
        results[arm] = stats
    return results


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("job", type=Path)
    print(json.dumps(audit(p.parse_args().job), indent=2))
