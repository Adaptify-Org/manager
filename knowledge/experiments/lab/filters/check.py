"""Recompute the saved filter comparisons; no external code, network or model calls."""

import csv
import hashlib
import json
from pathlib import Path

here = Path(__file__).resolve().parent


def digest(text):
    return hashlib.sha256(text.encode()).hexdigest()


def load(name):
    return json.loads((here / name).read_bytes())


def small():
    rows = load("results.json")
    frozen = load("../shell-pairs/rtk.json")["samples"]
    extra = load("extra.json")
    assert len(rows) == 25 and len(frozen) == 14 and len(extra) == 8
    sets = {row["name"]: row["facts"] for row in frozen}
    sets.update({name: data[-1] for name, data in extra.items()})
    assert list(sets) == [r["name"] for r in rows[:22]]
    for i, f in enumerate(frozen):
        r = rows[i]
        assert r["exit"] == f["plain"]["status"]
        assert r["raw_sha256"] == f["plain"]["sha256"]
        assert r["bodies"]["plain"]["tokens"] == f["plain"]["tokens"]
    engines = list(rows[0]["bodies"])
    for row in rows:
        raw = row["bodies"]["plain"]
        assert row["raw_sha256"] == raw["sha256"] and not raw["absent"]
        if "raw" in row:
            assert digest(row["raw"]) == row["raw_sha256"]
        assert list(row["bodies"]) == engines
        for m in row["bodies"].values():
            facts = sets.get(row["name"], [])
            assert set(m["absent"]) <= set(facts)
            if "body" in m:
                assert digest(m["body"]) == m["sha256"]
                assert len(m["body"].encode()) == m["bytes"]
                assert m["absent"] == [x for x in facts if x not in m["body"]]
    for sub in (rows[:14], rows[14:22]):
        total = sum(len(sets[r["name"]]) for r in sub)
        print(len(sub), "fixtures: body tokens and literal checks")
        for name in engines:
            metrics = [r["bodies"][name] for r in sub]
            missed = sum(len(m["absent"]) for m in metrics)
            print(name, sum(m["tokens"] for m in metrics), f"{total - missed}/{total}")


def read_ledger():
    with (here / "external.csv").open(newline="") as f:
        rows = [
            {k: v if k in ("family", "source") else int(v) for k, v in r.items()}
            for r in csv.DictReader(f)
        ]
    assert [r["row"] for r in rows] == list(range(1, 619))
    assert {r["family"] for r in rows} == set(load("labels.json"))
    for r in rows:
        assert r["plain_kept"] == r["gold"] and r["eligible"] in (0, 1)
        assert all(0 <= v <= r["gold"] for k, v in r.items() if k.endswith("_kept"))
        if r["eligible"]:
            assert 16384 < r["plain_bytes"] <= 262144
    return rows


def show(rows):
    def complete(r, name):
        return r["gold"] > 0 and r["gold"] == r[name + "_kept"]

    def select(r, name):
        if r["eligible"] and 0 < r[name + "_bytes"] < r["Manager_bytes"]:
            return name
        return "Manager"

    gold = sum(r["gold"] > 0 for r in rows)
    before = {r["row"] for r in rows if complete(r, "Manager")}
    print(
        len(rows),
        "rows;",
        gold,
        "with references; tokens, complete, mean recall, lost/gained vs Manager",
    )
    for name in ("plain", "Manager", "Sieve", "token-saver", "sqz", "chop"):
        for gated in [False] if name in ("plain", "Manager") else [False, True]:
            selected = [(r, select(r, name) if gated else name) for r in rows]
            total = sum(r[k + "_tokens"] for r, k in selected)
            after = {r["row"] for r, k in selected if complete(r, k)}
            recall = (
                sum(r[k + "_kept"] / r["gold"] for r, k in selected if r["gold"]) / gold
            )
            print(
                ("gated " if gated else "") + name,
                total,
                len(after),
                f"{recall:.1%}",
                len(before - after),
                len(after - before),
            )


if __name__ == "__main__":
    small()
    all_rows = read_ledger()
    tool = [r for r in all_rows if r["family"] != "read_file"]
    show(tool)
    print("Non-read without the one >256 KiB output:")
    show([r for r in tool if r["plain_bytes"] <= 262144])
    print("File reads:")
    show([r for r in all_rows if r["family"] == "read_file"])
