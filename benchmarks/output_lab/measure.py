"""Local preview comparison; only a pinned, non-executable tokenizer file is fetched."""

import hashlib
import json
import os
import subprocess
import tempfile
from pathlib import Path

import httpx
import tokenizers

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
DIRECT = ROOT / "internal/direct"
REV = "46a050bec13002ad29ee795c16e61cf4fa3c4a9c"
SHA = "19e773648cb4e65de8660ea6365e10acca112d42a854923df93db4a6f333a82d"


def tokenizer():
    p = HERE.parent / ".cache/glm-tokenizer.json"
    if not p.exists():
        url = f"https://huggingface.co/zai-org/GLM-5.3-Flash/resolve/{REV}/tokenizer.json"
        with httpx.stream("GET", url, follow_redirects=True, trust_env=False, timeout=30) as r:
            r.raise_for_status()
            data = bytearray()
            for b in r.iter_bytes():
                data.extend(b)
                if len(data) > 30_000_000:
                    raise ValueError("oversized tokenizer")
        if hashlib.sha256(data).hexdigest() != SHA:
            raise ValueError("unexpected tokenizer")
        p.parent.mkdir(exist_ok=True, parents=True)
        p.write_bytes(data)
    if hashlib.sha256(p.read_bytes()).hexdigest() != SHA:
        raise ValueError("unexpected tokenizer")
    return tokenizers.Tokenizer.from_file(str(p))


def fixtures():
    # Span both ordinary and hostile cases for clipping; marks never enter the preview code.
    for name, pct, line in [
        ("error-early", 9, "fatal: include not found: graph.inc"),
        ("error-middle", 37, "error: invalid binding widget.cc:341"),
        ("error-late", 88, "--- FAIL: TestReadOnlyVolume"),
        ("plain-middle", 50, "selected profile: terrain-47"),
        ("plain-early", 15, "artifact uploaded: out/7b391.so"),
        ("plain-late", 82, "retry after 43 seconds"),
        (
            "trace",
            62,
            'Traceback (most recent call last):\n  File "parser.py", line 148\nTypeError: unexpected key',
        ),
        ("decoy", 42, "error: actual missing dependency alpha-71"),
        ("repeat", 27, "recovered worker 33 on socket 8"),
        ("multilingual", 44, "错误: 找不到配置文件 配置-九十八"),
        ("slim", 47, "failed: unit 418"),
        ("short", 35, "expected 0 received 11"),
    ]:
        n = {"short": 25, "slim": 730}.get(name, 2300)
        rows = [
            f"[{i:05d}] component module_{i % 121:04d} checked in {i % 101} ms\n" for i in range(n)
        ]
        if name == "repeat":
            rows = ["waiting for the next process update\n"] * n
        if name == "decoy":
            rows[300] = "error: transient network failure, recovered\n"
        rows[n * pct // 100] = line + "\n"
        markers = ["build: amethyst-39", line, "last event: job-721"]
        yield name, markers[0] + "\n" + "".join(rows) + markers[2] + "\n", markers


def window(raw, encoding, edge):
    if len(encoding.ids) <= edge * 2:
        return raw
    stop = encoding.offsets[edge - 1][1]
    start = encoding.offsets[-edge][0]
    return (
        raw[:stop]
        + f"\n[output truncated] {len(raw[stop:start].encode())} bytes omitted\n"
        + raw[start:]
    )


def previews(samples):
    with tempfile.TemporaryDirectory() as td:
        work = Path(td)
        overlay = work / "overlay.json"
        overlay.write_text(
            json.dumps(
                {
                    "Replace": {
                        str(DIRECT / "shell_preview_test.go"): str(HERE / "preview_test.go.in"),
                    }
                }
            )
        )
        data = work / "raw.json"
        data.write_text(json.dumps(samples))
        subprocess.run(
            [
                "go",
                "test",
                "-count=1",
                "-mod=readonly",
                "-overlay",
                str(overlay),
                "-run",
                "^TestPreview",
                "./internal/direct",
            ],
            cwd=ROOT,
            env=dict(os.environ, PREVIEW_DATA=str(data), GOPROXY="off"),
            check=True,
        )
        return json.loads((work / "raw.json.result").read_text())


def historical(t):
    rows = {}
    for job in [
        "20261218-113041-932316-smoke",
        "20261218-140406-944707-smoke",
        "20261218T151400-848124Z-fast",
    ]:
        files = list((HERE.parent / "results" / job).glob("**/trajectory.json"))
        if not files:
            continue
        vals = [
            r["content"]
            for f in files
            for s in json.loads(f.read_text())["steps"]
            for r in s.get("observation", {}).get("results", [])
            if isinstance(r["content"], str)
        ]
        sizes = [len(t.encode(v, add_special_tokens=False).ids) for v in vals]
        rows[job] = {
            "trials": len(files),
            "observations": len(vals),
            "max_tokens": max(sizes, default=0),
            "over10k": sum(n > 10000 for n in sizes),
            "over16KiB": sum(len(v.encode()) > 16384 for v in vals),
            "already_cut": sum("[output truncated]" in v for v in vals),
        }
    return rows


def main():
    t = tokenizer()
    samples = list(fixtures())
    outputs = previews([raw for _, raw, _ in samples])
    summary = {}
    details = {}
    for (name, raw, markers), formatted in zip(samples, outputs, strict=True):
        enc = t.encode(raw, add_special_tokens=False)
        formatted.update(raw=raw, **{f"{n}+{n}": window(raw, enc, n) for n in [5000, 2000]})
        details[name] = {}
        for method, text in formatted.items():
            count = len(t.encode(text, add_special_tokens=False).ids)
            seen = [m in text for m in markers]
            details[name][method] = {"tokens": count, "bytes": len(text.encode()), "visible": seen}
            row = summary.setdefault(method, {"tokens": 0, "markers": 0, "all": 0, "misses": []})
            row["tokens"] += count
            row["markers"] += sum(seen)
            row["all"] += int(all(seen))
            if not all(seen):
                row["misses"].append(name)
    result = {
        "tokenizer": SHA,
        "revision": REV,
        "library": tokenizers.__version__,
        "summary": summary,
        "cases": details,
        "previous": historical(t),
        "files": {
            str(f.relative_to(ROOT)): hashlib.sha256(f.read_bytes()).hexdigest()
            for f in [
                Path(__file__),
                DIRECT / "shell_preview.go",
                HERE / "preview_test.go.in",
                DIRECT / "shell_output.go",
            ]
        },
    }
    out = HERE.parent / "results" / ("output-preview-" + os.urandom(4).hex())
    out.mkdir(mode=0o700, parents=True)
    (out / "results.json").write_text(json.dumps(result, indent=2))
    for method, row in summary.items():
        print(method, row)
    print(result["previous"])
    print(out)


if __name__ == "__main__":
    main()
