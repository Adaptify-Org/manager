"""Count literal indicators in six local benchmark archives. No command execution."""

import json
import re
from collections import Counter
from pathlib import Path

base = Path(__file__).resolve().parents[4] / "benchmarks/results"
totals = Counter()
for tag in [
    "20261218-103804-775415",
    "20261218-113041-932316",
    "20261218-140406-944707",
    "20261219-161733-514400",
    "20261219-181751-463408",
    "20261220-020236-355469",
]:
    for f in (base / (tag + "-smoke")).glob("*/agent/trajectory.json"):
        assert (
            json.loads((f.parents[1] / "result.json").read_bytes())["config"]["agent"][
                "kwargs"
            ]["mock"]
            is False
        )
        totals["sessions"] += 1
        for step in json.loads(f.read_bytes())["steps"]:
            for call in step.get("tool_calls", []):
                if call["function_name"] != "bash":
                    continue
                totals["requests"] += 1
                first = call["arguments"]["command"].strip().split(maxsplit=1)
                if first and first[0] in ("sleep", "pip", "pip3", "apt-get", "nohup"):
                    totals["leading " + first[0]] += 1
            for obs in step.get("observation", {}).get("results", []):
                totals["returned"] += 1
                s = obs["content"]
                for name in ("python", "python3", "pgrep", "git", "sudo"):
                    if re.search(
                        r"(?m)^.*?\b" + name + r": (?:command )?not found\s*$", s
                    ):
                        totals["not found: " + name] += 1
                if re.search(
                    r"(?m)^(?:ImportError|ModuleNotFoundError): No module named ", s
                ):
                    totals["import error"] += 1
assert totals["sessions"] == 32 and totals["returned"] == 384
print(json.dumps(totals, sort_keys=True))
