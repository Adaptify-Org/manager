"""Build preview-only overlays for ARM64 Docker. No product files or installs changed."""

import fcntl
import json
import os
import shutil
import subprocess
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
BIN = HERE.parent / ".cache/context-lab"
DIRECT = ROOT / "internal/direct"


def main():
    BIN.mkdir(parents=True, exist_ok=True)
    with (BIN / "run.lock").open("a") as lock, tempfile.TemporaryDirectory(dir=BIN) as temp:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        work = Path(temp)
        src = DIRECT / "local.go"
        text = src.read_text()
        if text.count("logs.commandPreview(&output, script, status)") != 1:
            raise ValueError("shell output binding changed")
        replacement = {}
        for name, binding in (("standard", "shellOutput"), ("compact", "compactOutput")):
            local = work / (name + ".txt")
            local.write_text(
                text.replace("var output compactOutput", "var output " + binding).replace(
                    "logs.commandPreview(&output, script, status)", "output.preview()"
                )
            )
            replacement[name] = {str(src): str(local)}
        overlay = work / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {}}))
        subprocess.run(
            [
                "go",
                "test",
                "-race",
                "-count=1",
                "-overlay",
                str(overlay),
                "-run",
                "^Test(Preview|LiveShell|ShellOutput|LocalCommand)",
                "./internal/direct",
            ],
            cwd=ROOT,
            check=True,
        )
        env = dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0")
        for name, package in [
            ("standard", "./cmd/manager"),
            ("compact", "./cmd/manager"),
            ("saved", "./cmd/manager"),
            ("relay", "./benchmarks/relay"),
        ]:
            overlay.write_text(json.dumps({"Replace": replacement.get(name, {})}))
            subprocess.run(
                [
                    "go",
                    "build",
                    "-trimpath",
                    "-mod=readonly",
                    "-overlay",
                    str(overlay),
                    "-o",
                    str(work / name),
                    package,
                ],
                env=env,
                cwd=ROOT,
                check=True,
            )
        for arm in ("standard", "compact", "saved"):
            out = BIN / arm
            out.mkdir(exist_ok=True)
            (work / arm).replace(out / "manager")
            shutil.copy2(work / "relay", out / "relay")


if __name__ == "__main__":
    main()
