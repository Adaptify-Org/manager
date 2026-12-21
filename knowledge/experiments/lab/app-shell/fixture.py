"""Synthetic help-desk records and independent answer key. No network or model."""

import json
from datetime import datetime, timedelta


def export():
    customers, tickets, messages = [], [], []
    for i, name in enumerate(
        (
            "Amber Labs",
            "Nori",
            "Cedar Ltd",
            "North Wind",
            "Moss",
            "Wren",
            "Maple",
            "Sun Bird",
        )
    ):
        customers.append(
            {
                "id": f"C{i + 1:02}",
                "name": name,
                "plan": ("Pro", "Basic", "Pro", "Pro")[i % 4],
            }
        )
    for i in range(24):
        ticket = {
            "id": f"T{101 + i}",
            "customer_id": customers[i % 8]["id"],
            "status": ("open", "pending", "closed", "open", "closed")[i % 5],
            "subject": ("Address update", "Delayed shipment", "Receipt copy")[i % 3],
        }
        tickets.append(ticket)
        public_customer = i % 3 != 1
        start = datetime(2026, 11, 1) + timedelta(hours=(i * 13) % 29)
        for j, (role, body) in enumerate(
            [
                ("customer", "Can you help?"),
                ("agent", "Checking this now."),
                ("customer", "Any update?")
                if public_customer
                else ("agent", "Please confirm your details."),
                ("agent", "Flag for next shift."),
            ]
        ):
            at = (start + timedelta(minutes=j * 5)).strftime("%Y-%m-%dT%H:%M:%SZ")
            messages.append(
                {
                    "id": f"M{len(messages) + 1:03}",
                    "ticket_id": ticket["id"],
                    "author": role,
                    "at": at,
                    "public": j != 3,
                    "body": body,
                }
            )
    return {"customers": customers, "tickets": tickets, "messages": messages[::-1]}


def inputs(data):
    return {
        "export/" + name + ".jsonl": "".join(json.dumps(row) + "\n" for row in rows)
        for name, rows in data.items()
    }


def answer(data):
    customers = {c["id"]: c for c in data["customers"]}
    latest = {}
    for m in sorted(data["messages"], key=lambda x: x["at"]):
        if m["public"]:
            latest[m["ticket_id"]] = m
    rows = []
    for t in data["tickets"]:
        customer, reply = customers[t["customer_id"]], latest[t["id"]]
        if (
            t["status"] != "closed"
            and customer["plan"] == "Pro"
            and reply["author"] == "customer"
        ):
            rows.append((reply["at"], t["id"], customer["name"]))
    return {
        "count": len(rows),
        "pairs": [[ticket, name] for _, ticket, name in sorted(rows)],
    }


def changed():
    data = export()
    data["messages"].append(
        {
            "id": "M097",
            "ticket_id": "T101",
            "author": "agent",
            "at": "2026-11-04T00:00:00Z",
            "public": True,
            "body": "Updated.",
        }
    )
    return data
