"""Offline study against current preview and prior public synthetic fixtures. No provider."""

import hashlib
import json
import os
import subprocess as sp
import sys
import tempfile
from pathlib import Path

import tokenizers

here = Path(__file__).resolve().parent
root = here.parents[3]
direct = root / "internal/direct"
bench = root / "benchmarks"
sys.path.insert(0, str(bench / "output_lab"))
from measure import SHA, fixtures

cache = bench / ".cache/glm-tokenizer.json"
assert hashlib.sha256(cache.read_bytes()).hexdigest() == SHA
enc = tokenizers.Tokenizer.from_file(str(cache))


def tokens(s):
    return len(enc.encode(s, add_special_tokens=False).ids)


def go(*args, expected=0, extra=None):
    env = {k: os.environ[k] for k in ["PATH", "HOME", "TMPDIR"] if k in os.environ}
    env.update(GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local", GOENV="off")
    run = sp.run(
        ["go", "test", "-count=1", "-mod=readonly", *args],
        cwd=root,
        env={**env, **(extra or {})},
        capture_output=True,
        timeout=60,
        check=False,
    )
    if run.returncode != expected:
        raise ValueError((run.stderr + run.stdout)[-900:])
    return run.stdout.decode()


def replace(text, old, new):
    if text.count(old) != 1:
        raise ValueError("check changed input: " + old)
    return text.replace(old, new)


def overlays(arm):
    files = {direct / "zz_preview_research_test.go": here / "measure_test.go.txt"}
    path = direct / "shell_preview.go"
    src = (bench / "output_lab/compact.go.in").read_text()
    assert (
        hashlib.sha256(src.encode()).hexdigest()
        == "d97b91c6a5ae75f02031078a3ec30a263be8ad2ed0788d72ed17ecf43a2f4ff8"
    )
    if arm == "base":
        files[path] = bench / "output_lab/compact.go.in"
    elif arm == "cutoff":
        src = replace(
            src,
            "return excerpt(foldLines(w.raw), true)",
            """text:=excerpt(foldLines(w.raw), true)
        if len(text)+256 >= len(w.raw) { return string(w.raw) }
        return text""",
        )
        files[path] = write("cutoff.go", src)
    elif arm == "split":
        src = replace(
            src,
            "for pos := 0; pos < len(middle); {",
            "first,last:=-1,-1\n for pos := 0; pos < len(middle); {",
        )
        src = replace(
            src, "offset = pos\n\t\t\t\tbreak", "if first<0 {first=pos};last=pos"
        )
        src = replace(
            src,
            "pos += len(line) + 1\n\t\t}",
            """pos+=len(line)+1
        }
        if first>=0 {offset=first;if last-first>previewMiddle{return splitMiddle(raw,start,end,first,last)}}""",
        )
        files[path] = write("split.go", src)
        files[direct / "zz_preview_split.go"] = here / "split.go.txt"
    ov = write(
        "overlay.json",
        json.dumps({"Replace": {str(k): str(v) for k, v in files.items()}}),
    )
    go(
        "-overlay=" + str(ov),
        "-run",
        "^TestPreviewResearch$",
        "./internal/direct",
        extra={"LAB_INPUT": str(data)},
    )
    return json.loads(Path(str(data) + ".result").read_bytes())


with tempfile.TemporaryDirectory() as td:

    def write(name, s):
        path = Path(td) / name
        path.write_text(s)
        return path

    rows = []
    marks = {}

    def add(name, text, markers=None, session=""):
        rows.append({"name": name, "text": text, "session": session})
        if markers:
            marks[name] = markers

    logs = go("-json", "./internal/board", "./internal/inbox", "./internal/harness")
    assert len(logs) > 35000 and logs.isascii()
    source = root / "internal/inbox/inbox.go"
    changed = replace(source.read_text(), "recentIDs   = 128", "recentIDs   = 256")
    ov = write(
        "inbox.json",
        json.dumps({"Replace": {str(source): str(write("different.go", changed))}}),
    )
    bad = go(
        "-overlay=" + str(ov),
        "-v",
        "-run",
        "^TestInboxRetryWindow$",
        "./internal/inbox",
        expected=1,
    )
    assert "message_conflict" in bad and "duplicate=true" in bad
    size = 16384
    for delta in [0, 1, 16, 64, 128, 192, 256, 320, 512, 1024]:
        add("go-" + str(delta), logs[: size + delta])
        u = (
            "".join(f"file-{j:04d} · 状态正常 🔧\n" for j in range(1500))
            .encode()[: size + delta]
            .decode("utf8", "ignore")
        )
        add("utf-" + str(delta), u + "x" * (size + delta - len(u.encode())))
    for i in range(8):
        add("tiny" + str(i), logs[: size + 16], session="one")
    add("ninth", logs, session="one")
    for n, text, items in fixtures():
        add("prior-" + n, text, items[1:2])

    def filler(n):
        return "".join(f"unit {i:04d} passed in 1.0 seconds\n" for i in range(n))

    def case(name, events, answers):
        add(
            "extra-" + name,
            filler(360) + filler(360).join(events) + filler(360),
            answers,
        )

    first = "error: failure at source A\n"
    second = "error: failure at source B\n"
    third = "error: failure at source C\n"
    case(
        "long",
        [first + filler(48) + "first detail: oracle-99\n", second],
        ["first detail: oracle-99", second],
    )
    case(
        "decoy-last",
        [first + filler(46) + "cause=route-11\n", "error: example, ignored\n"],
        ["cause=route-11"],
    )
    case("triple", [first, second, third], [first, second, third])
    case(
        "unicode",
        ["error: 一次 🔧\n" + "測試✓" * 1500 + "\n", "error: later 🌿\n"],
        ["一次 🔧", "later 🌿"],
    )
    add(
        "extra-real",
        logs[:21000] + "\n" + bad + logs[21000:],
        ["message_conflict", "duplicate=true"],
    )
    add(
        "extra-recovered",
        logs[:10500]
        + "\nerror: recovered earlier\n"
        + logs[10500:24500]
        + "\n"
        + bad
        + logs[24500:],
        ["message_conflict", "duplicate=true"],
    )
    # Compare delivered content only. Never copy or run archived shell commands.
    count = 0
    for tag in [
        "20261218-103804-775415",
        "20261218-113041-932316",
        "20261218-140406-944707",
        "20261219-161733-514400",
    ]:
        for path in sorted(
            (bench / "results" / (tag + "-smoke")).glob("*/agent/trajectory.json")
        ):
            for step in json.loads(path.read_bytes())["steps"]:
                for r in step.get("observation", {}).get("results", []):
                    add("archive-" + str(count), r["content"].partition("\n")[2])
                    count += 1
    assert count == 311
    data = write("input.json", json.dumps(rows))
    print("raw Go bytes", len(logs), "failure bytes", len(bad))
    allarms = {a: overlays(a) for a in ["base", "cutoff", "split", "strict"]}
    assert (
        allarms["base"]["tiny7"]["count"] == 8 and not allarms["base"]["ninth"]["saved"]
    )
    assert (
        not allarms["strict"]["tiny7"]["count"] and allarms["strict"]["ninth"]["saved"]
    )
    for row in rows:
        name = row["name"]
        a, b = allarms["base"][name], allarms["strict"][name]
        if name.startswith("archive-"):
            assert a["same"] and b["same"]
        if name != "ninth" and a["text"] != b["text"]:
            assert b["same"] and len(b["text"].encode()) <= len(a["text"].encode()), (
                name,
                b["same"],
                len(row["text"].encode()),
                len(a["text"].encode()),
                len(b["text"].encode()),
                a["saved"],
                b["saved"],
            )
    for arm, results in allarms.items():
        print(
            arm,
            "unchanged returned sample",
            sum(results[f"archive-{i}"]["same"] for i in range(count)),
            "tiny files",
            results["tiny7"]["count"],
            "ninth saved",
            results["ninth"]["saved"],
        )
        for prefix in ["prior-", "extra-"]:
            keys = [k for k in marks if k.startswith(prefix)]
            hits = {
                k[len(prefix) :]: [int(m in results[k]["text"]) for m in marks[k]]
                for k in keys
            }
            print(
                prefix,
                "markers",
                sum(map(sum, hits.values())),
                "of",
                sum(map(len, hits.values())),
                "tokens",
                sum(tokens(results[k]["text"]) for k in keys),
                "misses",
                {k: v for k, v in hits.items() if not all(v)},
            )
    for prefix in ["go-", "utf-"]:
        for k, r in allarms["base"].items():
            if not k.startswith(prefix):
                continue
            for arm in ["cutoff", "strict"]:
                v = allarms[arm][k]
                a, b = r["text"], v["text"]
                if a != b:
                    print(
                        arm,
                        k,
                        "bytes saved",
                        len(a.encode()) - len(b.encode()),
                        "tokens saved",
                        tokens(a) - tokens(b),
                        "files",
                        int(r["saved"]),
                        int(v["saved"]),
                    )
