"""Build the normal Linux Manager and a single observation-only Go overlay."""

import json
import os
import shutil
import subprocess
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
DIRECT = ROOT / "internal/direct"
ARMS = ("current", "events")


def build(work, *, base_overlay=None):
    # The notice is now part of Manager (internal/direct/memory_events.go). The
    # "events" arm is the working tree; "current" is the same tree kept quiet.
    source = DIRECT / "memory_events.go"
    text = source.read_text()
    if text.count('"/proc/self/cgroup"') != 1:
        raise ValueError("Memory notice implementation changed")
    patched = work / "quiet-memory.txt"
    patched.write_text(text.replace('"/proc/self/cgroup"', '"/nonexistent/manager-memory-lab"'))
    base_overlay = dict(base_overlay or {})
    baseline = work / "baseline.json"
    baseline.write_text(json.dumps({"Replace": {**base_overlay, str(source): str(patched)}}))
    overlay = work / "overlay.json"
    overlay.write_text(json.dumps({"Replace": base_overlay}))
    subprocess.run(
        [
            "go",
            "test",
            "-race",
            "-count=1",
            "-overlay",
            str(overlay),
            "-run",
            "^Test(MemoryNotice|LocalCommand|OneShotShellLimit)",
            "./internal/direct",
        ],
        cwd=ROOT,
        check=True,
    )
    env = dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0")

    def compile_go(binary, package, *flags):
        subprocess.run(
            ["go", "build", "-trimpath", "-mod=readonly", *flags, "-o", str(binary), package],
            env=env,
            cwd=ROOT,
            check=True,
        )

    compile_go(work / "relay", "./benchmarks/relay")
    for arm in ARMS:
        dest = work / arm
        dest.mkdir()
        flags = ["-overlay", str(overlay if arm == "events" else baseline)]
        compile_go(dest / "manager", "./cmd/manager", *flags)
        shutil.copyfile(work / "relay", dest / "relay")
