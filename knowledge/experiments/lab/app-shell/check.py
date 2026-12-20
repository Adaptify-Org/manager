"""Verify the archived synthetic view and four trials. No model or shell calls."""

import csv
import hashlib
import json
import re
from pathlib import Path

from fixture import answer, changed, export, inputs

here = Path(__file__).resolve().parent


def load(name):
    return json.loads((here / (name + ".json")).read_bytes())


def sha(s):
    return hashlib.sha256(s.encode()).hexdigest()


def table(name):
    with (here / "view" / (name + ".tsv")).open() as f:
        return list(csv.DictReader(f, delimiter="\t"))


source = export()
raw = inputs(source)
derived = {
    f.relative_to(here).as_posix(): f.read_text()
    for f in (here / "view").rglob("*")
    if f.is_file()
}
assert len(derived) == 12
full = {**derived, **{k.replace("export/", "view/raw/"): v for k, v in raw.items()}}
customers = {c["id"]: c for c in source["customers"]}
tickets = {t["id"]: t for t in source["tickets"]}
for name, rows in source.items():
    assert len(rows) == len(table(name))
    assert {r["id"] for r in rows} == {r[name[:-1] + "_id"] for r in table(name)}
for m, row in zip(sorted(source["messages"], key=lambda x: x["at"]), table("messages")):
    assert m["id"] == row["message_id"]
    assert all(m[key] == row[key] for key in ("at", "author", "body", "ticket_id"))
    assert row["visibility"] == ("public" if m["public"] else "internal")
    assert row["customer_id"] == tickets[m["ticket_id"]]["customer_id"]
for row in table("tickets"):
    ticket = tickets[row["ticket_id"]]
    customer = customers[ticket["customer_id"]]
    assert all(row[k] == ticket[k] for k in ("status", "subject", "customer_id"))
    assert (row["customer_name"], row["plan"]) == (customer["name"], customer["plan"])
    msgs = [m for m in source["messages"] if m["ticket_id"] == ticket["id"]]
    last = max((m for m in msgs if m["public"]), key=lambda m: m["at"])
    assert (row["last_public_author"], row["last_public_body"]) == (
        last["author"],
        last["body"],
    )
    assert int(row["messages"]) == len(msgs)
    assert row["first_message_at"] == min(m["at"] for m in msgs)
    assert row["last_message_at"] == max(m["at"] for m in msgs)
for row in table("customers"):
    customer = customers[row["customer_id"]]
    assert (row["name"], row["plan"]) == (customer["name"], customer["plan"])
    linked = [t for t in tickets.values() if t["customer_id"] == customer["id"]]
    assert int(row["tickets"]) == len(linked) and row["ticket_ids"].split(",") == [
        t["id"] for t in linked
    ]
    for status in ("open", "pending", "closed"):
        assert int(row[status]) == sum(t["status"] == status for t in linked)
    page = derived[
        "view/accounts/"
        + customer["id"]
        + "-"
        + customer["name"].lower().replace(" ", "-")
        + ".md"
    ]
    assert all("## " + t["id"] + " " in page for t in linked)

print("Verified 8 customer, 24 ticket and 96 message rows.")
tasks = load("tasks")
total = 0
for kind, files in [
    ("builder", raw),
    ("view", full),
    ("raw", raw),
    ("derived", derived),
]:
    r = load(kind)
    assert r["kind"] == kind and r["subtype"] == "success" and r["exit"] == 0
    assert r["tools"] == ["mcp__project__shell"] and r["model"] == ["claude-opus-5-5"]
    assert r["baseSha"] == sha((here.parent / "tidy/base.txt").read_text().strip())
    assert r["taskSha"] == sha(tasks["builder" if kind == "builder" else "question"])
    assert r["files"] == len(files) and r["size"] == sum(
        len(s.encode()) for s in files.values()
    )
    assert r["inputsSha"] == sha(json.dumps(files, sort_keys=True))
    assert r["intact"] and len(r["calls"]) <= 12 and r["seconds"] < 90
    if kind == "builder":
        assert (
            r["extra"] == r["viewFiles"] == len(full)
            and r["viewBytes"] == load("view")["size"]
        )
    else:
        assert not r["correct"] and not r["extra"]
        blocks = re.findall(r"```json\s*(.*?)\s*```", r["answer"], re.DOTALL)
        assert len(blocks) == 1 and json.loads(blocks[0]) == answer(source)
        assert r["answer"].strip() != blocks[0]
    print(kind, len(r["calls"]), "calls", r["seconds"], "s")
    total += r["usd"]
assert answer(source)["count"] == 9 and answer(changed())["count"] == 8
assert answer(source)["pairs"][1:] == answer(changed())["pairs"]
print(
    "3/3 ordered payloads; 0/3 standalone JSON. Source update: 9 -> 8. CLI estimate",
    round(total, 7),
)
