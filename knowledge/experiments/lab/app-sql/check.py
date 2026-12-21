"""Verify archived results against synthetic facts. Never execute saved SQL."""

import hashlib
import json
import sys
from pathlib import Path

here = Path(__file__).resolve().parent
sys.path.insert(0, str(here.parent / "app-shell"))
from fixture import changed, export


def load(name):
    return json.loads((here / (name + ".json")).read_bytes())


def digest(text):
    return hashlib.sha256(text.encode()).hexdigest()


def expected(data, removed=None):
    customers = {c["id"]: c for c in data["customers"] if c["id"] != removed}
    queue = []
    for t in data["tickets"]:
        customer = customers.get(t["customer_id"])
        if not customer or customer["plan"] != "Pro" or t["status"] == "closed":
            continue
        public = [
            m for m in data["messages"] if m["public"] and m["ticket_id"] == t["id"]
        ]
        if public:
            last = max(public, key=lambda m: (m["at"], m["id"]))
            if last["author"] == "customer":
                queue.append([t["id"], customer["name"], last["at"]])
    return sorted(queue, key=lambda row: (row[2], row[0]))


r, facts, task = load("result"), load("checks"), load("task")
assert r["baseSha"] == digest((here.parent / "tidy/base.txt").read_text().strip())
assert r["schemaSha"] == digest((here / "source.sql").read_text())
for key in ("request", "description"):
    assert r[key + "Sha"] == digest(task[key])
assert r["tools"] == ["mcp__project__sql"] and r["model"] == ["claude-opus-5-5"]
assert r["exit"] == 0 and r["subtype"] == "success" and len(r["calls"]) == 8
assert "9 tickets" in r["answer"] and "T101" in r["answer"]
assert (here / "reply_queue.sql").read_text() == facts["definition"].replace(
    "CREATE VIEW ", "CREATE TEMP VIEW ", 1
) + ";\n"
assert facts["blocked"] == [True] * 10
assert all(facts[k] for k in ("unchanged", "private", "only_view"))
assert facts["before"] == facts["old_read"] == expected(export())
latest = changed()
assert facts["new_read"] == facts["restored"] == expected(latest)
assert facts["revoked"] == expected(latest, "C03")
ids = {t["id"] for t in latest["tickets"] if t["customer_id"] != "C03"}
assert facts["scope"] == [
    len(latest["customers"]) - 1,
    len(ids),
    sum(m["ticket_id"] in ids for m in latest["messages"]),
]
latest["messages"].append(
    {
        **latest["messages"][-1],
        "id": "M098",
        "author": "customer",
        "body": "Still waiting.",
    }
)
assert facts["tie"] == expected(latest, "C03")
latest["messages"].append(
    {
        "id": "M099",
        "ticket_id": "T101",
        "author": "agent",
        "public": False,
        "at": "2026-11-05T00:00:00Z",
        "body": "Private note.",
    }
)
assert facts["internal"] == expected(latest, "C03")
print(
    "Verified all archived queue rows:",
    {
        k: len(facts[k])
        for k in (
            "before",
            "old_read",
            "new_read",
            "restored",
            "revoked",
            "tie",
            "internal",
        )
    },
)
