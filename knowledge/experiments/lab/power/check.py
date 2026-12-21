"""Check saved trial identities, workspace grades and outcome markers offline."""

import hashlib
import json
from pathlib import Path

here = Path(__file__).resolve().parent


def load(name):
    return json.loads((here / (name + ".json")).read_bytes())


total = 0
images = load("images")
for case, (order, task) in load("tasks").items():
    fixtures = set()
    for arm in order.split():
        r = load(case + "-" + arm)
        assert (r["case"], r["arm"]) == (case, arm)
        assert r["taskSha"] == hashlib.sha256(task.encode()).hexdigest()
        assert r["image"] == images[arm]["image"]
        fixtures.add(r["fixtureSha"])
        assert r["model"] == ["claude-opus-5-5"] and r["subtype"] == "success"
        assert 0 < len(r["calls"]) <= 12 and r["elapsed"] < 90
        assert all(r["checks"].values())
        tags = {tag for c in r["calls"] for tag in c["tags"]}
        if case == "billing":
            assert set(r["checks"]) == {"intact", "hidden", "total"}
            assert "1077" in r["answer"] and any(c["testOK"] for c in r["calls"])
            if arm == "dev":
                assert {"make", "sqliteCLI"} <= tags
        else:
            assert set(r["checks"]) == {"intact", "total", "csv", "single"}
            assert all(q in r["answer"] for q in ("17", "1682", "shipments.csv"))
            assert any(c["visible17"] for c in r["calls"])
            assert {"dev": "shellAsync", "plus": "pueue", "stock": "ts"}[arm] in tags
        print(case, arm, len(r["calls"]), "calls", r["elapsed"], "s")
        total += r["usd"]
    assert len(fixtures) == 1
print("5 records checked, CLI estimate", round(total, 7))
