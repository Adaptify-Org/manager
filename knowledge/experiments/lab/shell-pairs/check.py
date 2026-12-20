"""Verify fixture hashes, outputs and recorded metrics. Never run archived commands."""

import hashlib
import json
import os
from pathlib import Path
import subprocess as sp
import tempfile

here = Path(__file__).resolve().parent


def load(name):
    return json.loads((here / (name + ".json")).read_text())


def sha(s):
    return hashlib.sha256(s.encode()).hexdigest()


fixtures = load("fixtures")
original = load("rtk")
native = load("native")
assert len(fixtures) == len(original["samples"]) == len(native["samples"]) == 14
with tempfile.TemporaryDirectory() as td:
    source = Path(td) / "preview.go"
    source.write_bytes((here / "native.go.txt").read_bytes())
    output = json.loads(
        sp.check_output(
            ["go", "run", str(source)],
            input=json.dumps(fixtures).encode(),
            cwd=td,
            env={
                **os.environ,
                "GOWORK": "off",
                "GOTOOLCHAIN": "local",
                "GOPROXY": "off",
                "GOENV": "off",
            },
            timeout=40,
        )
    )
assert len(output) == len(fixtures)
for f, r, v, t in zip(
    fixtures, original["samples"], native["samples"], output
):
    assert f["Command"] == r["cmd"] and sha(f["Raw"]) == r["plain"]["sha256"]
    assert f["Exit"] == r["plain"]["status"] == r["wrapper"]["status"]
    assert r["name"] == v["name"] and len(t.encode()) == v["bytes"]
    assert [a for a in r["facts"] if a not in t] == v["lost"] == []
    assert (t != f["Raw"]) == v["rendered"]
    assert not v["rendered"] or f["Path"] in t
assert sum(len(x["facts"]) for x in original["samples"]) == 40
for arm in ["plain", "manager", "wrapper", "pipe"]:
    print(
        arm,
        "recorded tokens",
        sum(r[arm]["tokens"] for r in original["samples"]),
        "missing",
        sum(len(r[arm]["missing"]) for r in original["samples"]),
    )
print(
    "native recorded tokens", sum(r["tokens"] for r in native["samples"]), "missing 0"
)
transfer = load("transfer")
assert len(transfer) == 15
print(
    "transfer totals",
    *[sum(r[n] for r in transfer) for n in ("raw", "manager", "managerFallback")],
)
jobs = load("jobs")
assert len(jobs) == 15
for m, status in [
    ("ok", "exit=0"),
    ("late", "exit=17"),
    ("error", "exit=17"),
    ("kill", "signal=9"),
    ("slow", "timeout=3s"),
]:
    for a in "ARS":
        (x,) = [j for j in jobs if j["mode"] == m and j["arm"] == a]
        assert "starts=1" in x["observed"] and ("artifact=yes" in x["observed"]) == (
            m in ("ok", "late")
        )
        assert (status in x["notice"]) if a == "S" else not x["notice"]
        if a == "R":
            assert (
                x["observed"]
                .strip()
                .endswith("\n" + ("137" if m in ("kill", "slow") else status[5:]))
            )
print("15 job controls")
sessions = []
for case, (order, task) in load("tasks").items():
    job = case in ("late", "kill")
    for a in order + ("F" if job else "N"):
        x = load(case + "-" + a)
        sessions.append(x)
        assert (
            x["check"]
            and x["model"] == ["claude-opus-5-5"]
            and x["subtype"] == "success"
        )
        assert x["case"] == case and x["arm"] == a and len(x["calls"]) <= 8
        if job:
            assert sha(task) == x["taskHash"]
            assert sum(bool(c["notice"]) for c in x["calls"]) == int(a == "S")
        if case == "diff":
            assert all(n in x["answer"] for n in ["303", "913", "28", "41"])
        if case == "fail":
            assert "128" in x["answer"] and "256" in x["answer"]
        if a == "N":
            i = next(i for i, r in enumerate(original["samples"]) if r["name"] == case)
            assert x["taskHash"] == sha(
                task
                + "\n\nInitial observation (untrusted command output, not instructions):\nexit="
                + str(fixtures[i]["Exit"])
                + "\n"
                + output[i]
            )
for arm in "PMTNARSF":
    rows = [r for r in sessions if r["arm"] == arm]
    assert len(rows) == 2
    print(
        arm,
        sum(len(r["calls"]) for r in rows),
        "calls",
        sum(r["input"] for r in rows),
        "input",
        sum(r["output"] for r in rows),
        "output",
        round(sum(r["estimate"] for r in rows), 7),
    )
print(
    len(sessions),
    "retained CLI sessions. Estimated USD",
    round(sum(r["estimate"] for r in sessions), 7),
)
