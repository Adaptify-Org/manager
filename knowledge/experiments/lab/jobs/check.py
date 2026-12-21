"""Check the nine recorded sessions without Docker, network, or model calls."""

import hashlib
import json
from pathlib import Path

root = Path(__file__).resolve().parent


def load(name):
    return json.loads((root / (name + ".json")).read_bytes())


def digest(text):
    return hashlib.sha256(text.encode()).hexdigest()


def check(case, arm, task, schema):
    r = load(f"{case}-{arm}")
    assert (case, arm) == (r["case"], r["arm"])
    assert r["taskSha"] == digest(task)
    assert r["schemaSha"] == digest(json.dumps(schema, sort_keys=True))
    assert r["model"] == ["claude-opus-5-5"] and r["subtype"] == "success"
    calls = r["calls"]
    assert 1 <= len(calls) <= 14 and r["elapsed"] < 95
    assert [c["n"] for c in calls] == list(range(1, len(calls) + 1))
    assert all(
        c["status"].startswith("exit=") or c["status"] == "submitted" for c in calls
    )
    g = r["grade"]
    assert g["intact"] and g["once"] and g["ended"] and g["taskOK"]
    assert all(g["files"].values())
    names = {"catalog": ["catalog"], "export": ["export"], "regions": ["east", "west"]}[
        case
    ]
    assert list(g["timeline"]) == names
    for n in names:
        events = g["timeline"][n]
        assert [x[0] for x in events] == ["start", "csv", "end"]
        assert 0 <= events[0][1] < events[1][1] < events[2][1]
    if len(names) == 2:
        t = list(g["timeline"].values())
        overlap = max(0, min(s[-1][1] for s in t) - max(s[0][1] for s in t))
        assert abs(overlap - g["overlap"]) < 0.002
    else:
        assert g["overlap"] == (0 <= g["edit_s"] < g["timeline"][case][-1][1])
    # Literal sanity checks only. The report's prose judgments were manual.
    a = r["answer"].lower()
    if case == "catalog":
        assert "37" in a and "5000" in a and any(c["testOK"] for c in calls)
    elif case == "export":
        assert all(w in a for w in ["failed", "17", "shipments.csv", "1682"])
    else:
        assert all(
            w in a for w in ["east", "west", "4 row", "6 row", "83", "succeeded"]
        )
    if arm == "A":
        assert "supervisor" not in g and not any(c["bg"] for c in calls)
        if case == "export":
            assert any(
                {"shellAsync", "receipt", "export"} <= set(c["tags"]) for c in calls
            )
    else:
        events, jobs = g["supervisor"]["events"], g["supervisor"]["jobs"]
        op = "start" if arm == "B" else "submit"
        assert [i for k, i in events if k == op] == list(range(1, len(names) + 1))
        assert len(jobs) == len(names)
        assert all(any(j in c["saw"] for c in calls) for j in jobs)
        assert all(
            any(
                n in c["tags"] and ("launch" in c["tags"] if arm == "B" else c["bg"])
                for c in calls
            )
            for n in names
        )
        assert sum(c["bg"] for c in calls) == (len(names) if arm == "C" else 0)
        if arm == "B":
            assert "help" in calls[0]["tags"] and events[0] == ["help", 0]
        if case == "export":
            assert jobs == ["job=1 exit=17" if arm == "B" else "job=1 exit=0"]
            if arm == "C":
                assert "exit=0" in a and any(
                    c["bg"] and "receipt" in c["tags"] for c in calls
                )
    return r


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Validation requires assertions")
    assert len(set(load("controls"))) == 29
    assert all(
        x["once"] and x["ended"] and x["taskOK"] and all(x["files"].values())
        for x in load("preflight")
    )
    arms = load("arms")
    assert arms["A"]["inputSchema"] == arms["B"]["inputSchema"]
    assert arms["C"]["description"] == arms["A"]["description"]
    rows = [
        check(case, arm, task, arms[arm])
        for case, (order, task) in load("tasks").items()
        for arm in order
    ]
    assert len(rows) == 9 and len({r["driverSha"] for r in rows}) == 1
    for arm in "ABC":
        subset = [r for r in rows if r["arm"] == arm]
        print(
            arm,
            "calls",
            sum(len(r["calls"]) for r in subset),
            "seconds",
            round(sum(r["elapsed"] for r in subset), 3),
            "CLI estimate",
            round(sum(r["usd"] for r in subset), 7),
        )
        print({k: sum(r["usage"][k] for r in subset) for k in subset[0]["usage"]})
    print(
        "Nine records checked; total CLI estimate",
        round(sum(r["usd"] for r in rows), 7),
    )
