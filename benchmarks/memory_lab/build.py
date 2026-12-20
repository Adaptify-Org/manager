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
    source = DIRECT / "local.go"
    text = source.read_text()
    if text.count("err := cmd.Run()") != 1 or text.count("return result, nil") != 1:
        raise ValueError("Local shell implementation changed")
    patched = work / "events-local.txt"
    patched.write_text(
        text.replace(
            "err := cmd.Run()",
            """before, valid := labOOMCount()
    err := cmd.Run()
    after, known := labOOMCount()""",
        ).replace(
            "return result, nil",
            "return result + labMemoryNotice(before, valid, after, known), nil",
        )
    )
    baseline = work / "baseline.json"
    baseline.write_text(json.dumps({"Replace": base_overlay or {}}))
    overlay = work / "overlay.json"
    overlay.write_text(
        json.dumps(
            {
                "Replace": {
                    **(base_overlay or {}),
                    str(source): str(patched),
                    str(DIRECT / "lab_memory.go"): str(HERE / "events.go.in"),
                    str(DIRECT / "lab_memory_test.go"): str(HERE / "events_test.go.in"),
                }
            }
        )
    )
    subprocess.run(
        [
            "go",
            "test",
            "-race",
            "-count=1",
            "-overlay",
            str(overlay),
            "-run",
            "^Test(MemoryLab|LocalCommand|OneShotShellLimit)",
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
