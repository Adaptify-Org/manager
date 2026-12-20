"""Compare a local job with the same tasks on the frozen public board."""

import argparse
import csv
import gzip
import hashlib
import json
from collections import Counter, defaultdict
from datetime import datetime
from pathlib import Path
from statistics import mean
from urllib.request import urlopen

from run import DATA, ROOT, scored_reward, stage_tasks
from setup_model import EFFORT, MODEL, MODEL_ID

SNAPSHOT = "v0.1.18/20261217T171304Z"
URL = (
    "https://huggingface.co/buckets/harness-hub/harness-leaderboard/resolve/releases/"
    + SNAPSHOT
    + "/trials.csv.gz"
)
SHA = "9f45f64df2cf89416e0a467ca876a67cb2a8d482a65341b63976d5523e8dda3b"
BASELINES = ("claude-code", "pi", "opencode", "codex")


def baseline_file():
    path = ROOT / ".cache/trials.csv.gz"
    if not path.exists():
        path.parent.mkdir(exist_ok=True)
        with urlopen(URL, timeout=60) as response:
            data = response.read()
        if hashlib.sha256(data).hexdigest() != SHA:
            raise ValueError("unexpected leaderboard download")
        path.write_bytes(data)
    if hashlib.sha256(path.read_bytes()).hexdigest() != SHA:
        raise ValueError(f"wrong snapshot checksum; remove {path} and retry")
    return path


def baselines(benchmark, tasks, harnesses=BASELINES):
    rows = defaultdict(list)
    with gzip.open(baseline_file(), "rt") as file:
        for r in csv.DictReader(file):
            if (
                r["benchmark"] != benchmark
                or r["model"] != MODEL_ID
                or r["effort"] != EFFORT
                or (harnesses is not None and r["harness"] not in harnesses)
                or r["task"] not in tasks
                or r["verdict"] == "infra-excluded"
            ):
                continue
            rows[r["harness"]].append(
                (r["task"], r["verdict"] == "pass", r["tokens"], r["agent_s"], r["cost_usd"])
            )
    return rows


def local(out, plan, *, versions=None):
    rows = []
    for result in out.glob("*/result.json"):
        trial = json.loads(result.read_text())
        task = Path(trial["config"]["task"]["path"]).name
        agent = trial["config"]["agent"]
        if (
            trial["agent_info"]["name"] != "manager"
            or agent["model_name"] != plan["model"]
            or agent["kwargs"].get("mock") is not False
        ):
            raise ValueError(f"unexpected agent in {result}")
        if versions is not None:
            if trial["config"]["task"].get("git_commit_id") != plan["commit"]:
                raise ValueError(f"different dataset revision in {result}")
            versions.add(trial["agent_info"]["version"])
        reward = scored_reward(trial)
        if reward is None:
            print("Unscored:", result)
            continue
        usage = trial["agent_result"] or {}
        tokens = None
        if usage.get("n_input_tokens") is not None and usage.get("n_output_tokens") is not None:
            tokens = usage["n_input_tokens"] + usage["n_output_tokens"]
        times = trial["agent_execution"]
        seconds = (
            datetime.fromisoformat(times["finished_at"])
            - datetime.fromisoformat(times["started_at"])
        ).total_seconds()
        rows.append((task, reward >= 1, tokens, seconds, usage.get("cost_usd")))
    return rows


def validate_coverage(rows, names, attempts):
    if Counter(r[0] for r in rows) != Counter({t: attempts for t in names}):
        raise ValueError("incomplete or duplicated task results; no comparable score")


def summary(rows, names, attempts):
    validate_coverage(rows, names, attempts)

    def avg(field, fmt):
        if any(r[field] in (None, "") for r in rows):
            return "-"
        return format(mean(float(r[field]) for r in rows), fmt)

    passed = sum(r[1] for r in rows)
    return f"{passed:>4}/{len(rows):<4} {passed / len(rows):>7.1%} {avg(2, ',.0f'):>12} {avg(3, '.1f'):>10} {avg(4, '.4f'):>10}"


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument(
        "job", type=Path, nargs="?", help="Harbor job directory; omit for baselines only"
    )
    p.add_argument("--benchmark", choices=DATA, default="terminal-bench-2.1")
    p.add_argument("--stage", choices=["smoke", "pilot", "light", "full"], default="smoke")
    args = p.parse_args()
    benchmark = args.benchmark
    names = stage_tasks(benchmark, args.stage)
    if args.job:
        plan = json.loads((args.job / "plan.json").read_text())
        if plan.get("stage") == "fast":
            p.error("fast development jobs have no leaderboard score; read the job report.md")
        benchmark = plan["benchmark"]
        if (
            benchmark not in DATA
            or plan["model"] not in (MODEL, MODEL_ID + ":zai-org")
            or plan["effort"] != EFFORT
            or plan["commit"] != DATA[benchmark]["commit"]
        ):
            p.error("not a matching live job (fixture jobs have no leaderboard score)")
        names = plan["tasks"]
    rows = baselines(benchmark, set(names))
    print(f"{SNAPSHOT} | GLM-5.3-Flash low | {benchmark} | {len(names)} tasks")
    print("Harness          Passed     Rate   Tokens/try    Agent s    USD/try")
    for h in BASELINES:
        print(f"{h:<15}", summary(rows[h], names, 3))
    if args.job:
        try:
            print(
                f"{'Manager (local)':<15}", summary(local(args.job, plan), names, plan["attempts"])
            )
        except ValueError as e:
            p.error(str(e))


if __name__ == "__main__":
    main()
