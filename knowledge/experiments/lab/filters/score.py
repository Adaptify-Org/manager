"""Score local candidate bodies, in canonical test order. No downloads or command replay."""

import argparse
import hashlib
import json
from pathlib import Path

import tokenizers
from check import read_ledger

TEST_SHA = "1ead3be111439266370fbcc8ffabeadd38fbd1526bbd981d23347da013b20540"
TOKENIZER_SHA = "19e773648cb4e65de8660ea6365e10acca112d42a854923df93db4a6f333a82d"


def lines(body):
    return {s.strip() for s in body.split("\n") if s.strip()}


def references(sample):
    raw = sample["tool_output"].split("\n")
    gold = set()
    for span in sample["gold_spans"]:
        start, end = span["start_line"], span["end_line"]
        assert 1 <= start <= end <= len(raw)
        gold.update(lines("\n".join(raw[start - 1 : end])))
    return gold


def score(rows, samples, bodies, enc, verify):
    stats = {"tool": [], "read": []}
    for r, x, s in zip(rows, samples, bodies, strict=True):
        assert isinstance(s, str) and x["tool_type"] == r["family"]
        refs = references(x)
        assert r["gold"] == len(refs)
        kept = len(refs & lines(s))
        tokens = len(enc.encode(s, add_special_tokens=False).ids)
        if verify:
            assert [tokens, kept, len(s.encode())] == [
                r[verify + "_" + k] for k in ("tokens", "kept", "bytes")
            ], r["row"]
        stats["read" if x["tool_type"] == "read_file" else "tool"].append(
            (tokens, kept, len(refs))
        )
    for group, items in stats.items():
        labeled = [(k, n) for _, k, n in items if n]
        print(
            group,
            "tokens",
            sum(t for t, _, _ in items),
            "complete",
            sum(k == n for k, n in labeled),
            "of",
            len(labeled),
            "mean recall",
            round(sum(k / n for k, n in labeled) / len(labeled), 6),
        )


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("test", type=Path, help="Pinned canonical_test.jsonl")
    parser.add_argument(
        "candidate", type=Path, help="JSON array of 618 UTF-8 output strings"
    )
    parser.add_argument(
        "--verify", choices=["plain", "Manager", "Sieve", "chop", "sqz", "token-saver"]
    )
    args = parser.parse_args()
    raw = args.test.read_bytes()
    assert hashlib.sha256(raw).hexdigest() == TEST_SHA
    cache = Path(__file__).resolve().parents[4] / "benchmarks/.cache/glm-tokenizer.json"
    assert hashlib.sha256(cache.read_bytes()).hexdigest() == TOKENIZER_SHA
    score(
        read_ledger(),
        (json.loads(row) for row in raw.splitlines()),
        json.loads(args.candidate.read_bytes()),
        tokenizers.Tokenizer.from_file(str(cache)),
        args.verify,
    )
