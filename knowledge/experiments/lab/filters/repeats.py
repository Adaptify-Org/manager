"""Read the four local smoke archives. Emit counts, never commands or observations."""

import json
from collections import Counter
from hashlib import sha256
from pathlib import Path

import tokenizers

root = Path(__file__).resolve().parents[4] / "benchmarks"
cache = root / ".cache/glm-tokenizer.json"
assert (
    sha256(cache.read_bytes()).hexdigest()
    == "19e773648cb4e65de8660ea6365e10acca112d42a854923df93db4a6f333a82d"
)
enc = tokenizers.Tokenizer.from_file(str(cache))
counts = Counter()
for tag in [
    "20261218-103804-775415",
    "20261218-113041-932316",
    "20261218-140406-944707",
    "20261219-161733-514400",
]:
    group = root / "results" / (tag + "-smoke")
    for path in sorted(group.glob("*/agent/trajectory.json")):
        assert (
            json.loads((path.parents[1] / "result.json").read_text())["config"][
                "agent"
            ]["kwargs"]["mock"]
            is False
        )
        counts["sessions"] += 1
        commands, replies, pairs = set(), set(), set()
        for step in json.loads(path.read_text())["steps"]:
            calls = {a["tool_call_id"]: a for a in step.get("tool_calls", [])}
            for obs in step.get("observation", {}).get("results", []):
                call = calls.pop(obs["source_call_id"])
                assert call["function_name"] == "bash"
                cmd = call["arguments"]["command"]
                reply = obs["content"]
                body = reply.partition("\n")[2]
                n = len(enc.encode(body, add_special_tokens=False).ids)
                counts["results"] += 1
                counts["tokens"] += n
                pair = cmd, reply
                if cmd in commands:
                    counts["repeated_command"] += 1
                    counts["same_command_same_reply"] += pair in pairs
                if body.strip():
                    counts["nonempty"] += 1
                    if reply in replies:
                        counts["same_reply"] += 1
                        counts["same_tokens"] += n
                    if pair in pairs:
                        counts["same_pair_nonempty"] += 1
                        counts["same_pair_tokens"] += n
                commands.add(cmd)
                replies.add(reply)
                pairs.add(pair)
assert counts["sessions"] == 26 and counts["results"] == 311
print(json.dumps(counts, sort_keys=True, indent=2))
