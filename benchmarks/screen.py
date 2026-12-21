"""Private GLM screen, not an official promotion verdict."""

import argparse
import json
from collections import Counter
from pathlib import Path
from statistics import mean

from compare import SNAPSHOT, baselines, local, validate_coverage
from run import DATA, stage_tasks
from setup_model import EFFORT, MODEL

BENCHMARKS = ("terminal-bench-2.1", "deep-swe")


def rates(rows, attempts):
    result = []
    for benchmark in BENCHMARKS:
        trials = rows[benchmark]
        validate_coverage(trials, stage_tasks(benchmark, "light"), attempts)
        result.append(mean(row[1] for row in trials))
    return (mean(result), *result)


def candidate(jobs):
    rows = {}
    versions = set()
    for benchmark, job in zip(BENCHMARKS, jobs, strict=True):
        plan = json.loads((job / "plan.json").read_text())
        if (
            plan["benchmark"] != benchmark
            or plan["attempts"] != 1
            or plan["model"] != MODEL
            or plan["effort"] != EFFORT
            or plan["commit"] != DATA[benchmark]["commit"]
            or Counter(plan["tasks"]) != Counter(stage_tasks(benchmark, "light"))
        ):
            raise ValueError(f"{job}: expected the exact one-attempt {benchmark} GLM light set")
        rows[benchmark] = local(job, plan, versions=versions)
    if len(versions) != 1:
        raise ValueError("Both jobs must use one identical Manager build")
    return rates(rows, 1)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tb", type=Path)
    parser.add_argument("--swe", type=Path)
    args = parser.parse_args()
    if bool(args.tb) != bool(args.swe):
        parser.error("Supply both TB_JOB and SWE_JOB or neither")
    board = {b: baselines(b, set(stage_tasks(b, "light")), harnesses=None) for b in BENCHMARKS}
    harnesses = set.intersection(*(set(rows) for rows in board.values()))
    scores = {h: rates({b: board[b][h] for b in BENCHMARKS}, 3) for h in harnesses}
    leader = max(v[0] for v in scores.values())
    if args.tb:
        try:
            scores["Manager (local)"] = candidate((args.tb, args.swe))
        except (ValueError, KeyError, OSError) as exc:
            parser.error(str(exc))
    print(f"{SNAPSHOT} | GLM-5.3-Flash low | 1 of 3 screening setups")
    print("Harness               TB (87)    SWE (50)    Average")
    for name in sorted(scores, key=lambda h: (-scores[h][0], h)):
        macro, tb, swe = scores[name]
        print(f"{name:<21}{tb:>8.2%}{swe:>12.2%}{macro:>11.2%}")
    if args.tb:
        delta = 100 * (scores["Manager (local)"][0] - leader)
        print(f"Manager vs highest published GLM average: {delta:+.2f} percentage points.")
    print("Published: 3 attempts/task. Local: 1. Descriptive only, not a promotion verdict.")


if __name__ == "__main__":
    main()
