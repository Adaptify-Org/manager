#!/usr/bin/env python3
"""Stand-in for `python -u -m freehand.copilot_bridge`, used by both the Python and the Go side.

Freehand starts FREEHAND_COPILOT_PYTHON with `-u -m freehand.copilot_bridge`; this script ignores those arguments.
It reads one JSON request per line on stdin and answers from the script in $FAKE_COPILOT: a JSON object
{"starts": [...], "calls": [...]}. Every process start is counted in $FAKE_COPILOT_STATE (a file); `starts[n]`
(n = how many processes started before this one) may hold {"exit": true} to die at once. Request k (counted across
processes through the same file) is answered by `calls[k]`:
  {"events": [msg, ...]}  messages written first (e.g. {"event": ..., "data": ...})
  {"raw": "text"}         a raw line, written as is
  {"result": {...}}       the final message; {"echo": true} adds a summary of the request to output.content
  {"error": "x", "status": 5xx}
  {"sleep": s}            wait before answering
  {"exit": true}          die after writing (no result unless one was given)
"""
import json
import os
import sys
import time

spec = json.loads(os.environ.get("FAKE_COPILOT") or "{}")
state = os.environ.get("FAKE_COPILOT_STATE")


def bump(key: str) -> int:
    if not state:
        bump.local[key] = bump.local.get(key, 0) + 1
        return bump.local[key] - 1
    data = {}
    if os.path.exists(state):
        data = json.load(open(state))
    n = data.get(key, 0)
    data[key] = n + 1
    json.dump(data, open(state, "w"))
    return n


bump.local = {}


def out(text: str) -> None:
    sys.stdout.write(text)
    sys.stdout.flush()


starts = spec.get("starts") or []
n = bump("starts")
if n < len(starts) and starts[n].get("exit"):
    sys.exit(3)

calls = spec.get("calls") or []
for line in sys.stdin:
    request = json.loads(line)
    k = bump("calls")
    step = calls[k] if k < len(calls) else {"error": "script exhausted", "status": 500}
    if step.get("sleep"):
        time.sleep(step["sleep"])
    for message in step.get("events") or []:
        out(json.dumps(message) + "\n")
    if "raw" in step:
        out(step["raw"])
    if "result" in step:
        result = step["result"]
        if step.get("echo"):
            summary = {"operation": request.get("operation"), "keys": list(request), "model": request.get("model"),
                       "effort": request.get("effort"), "items": len(request.get("items") or []),
                       "tools": [t.get("name") for t in request.get("tools") or []],
                       "env": sorted(k for k in os.environ if k.startswith("COPILOT_PROVIDER") or k in ("GITHUB_COPILOT_API_TOKEN", "COPILOT_API_URL")),
                       "last": (request.get("items") or [None])[-1]}
            result = json.loads(json.dumps(result))
            result["output"]["content"] = (result["output"].get("content") or "") + " " + json.dumps(summary)
        out(json.dumps({"result": result}) + "\n")
    elif "error" in step:
        out(json.dumps({"error": step["error"], **({"status": step["status"]} if "status" in step else {})}) + "\n")
    if step.get("exit"):
        sys.exit(0)
