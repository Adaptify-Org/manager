"""Build baseline and related search side by side without editing the product tree."""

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
GOHAND = ROOT / "third_party/gohand"
LOOP = GOHAND / "internal/loop"


def main():
    BIN.mkdir(parents=True, exist_ok=True)
    with (BIN / "run.lock").open("a") as lock, tempfile.TemporaryDirectory(dir=BIN) as tmp:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        work = Path(tmp)
        env = dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0")
        for arm in ("exact", "related"):
            out = work / arm
            out.mkdir()
            src = out / "history.go.txt"
            shutil.copyfile(LOOP / "history.go", src)
            if arm == "related":
                subprocess.run(
                    ["patch", "-s", "-f", str(src), str(HERE / "related.patch")],
                    cwd=out,
                    check=True,
                )
            changes = {str(LOOP / "history.go"): str(src)}
            overlay = out / "overlay.json"
            overlay.write_text(json.dumps({"Replace": changes}))
            subprocess.run(
                [
                    "go",
                    "build",
                    "-trimpath",
                    "-mod=readonly",
                    "-overlay",
                    str(overlay),
                    "-o",
                    str(out / "manager"),
                    "./cmd/manager",
                ],
                cwd=ROOT,
                env=env,
                check=True,
            )
            if arm == "related":
                changes[str(LOOP / "history_search_test.go")] = str(
                    HERE / "history_search_test.go.in"
                )
                overlay.write_text(json.dumps({"Replace": changes}))
                subprocess.run(
                    [
                        "go",
                        "test",
                        "-race",
                        "-count=1",
                        "-overlay",
                        str(overlay),
                        "./internal/loop",
                    ],
                    cwd=GOHAND,
                    check=True,
                )
        subprocess.run(
            [
                "go",
                "build",
                "-trimpath",
                "-mod=readonly",
                "-o",
                str(work / "relay"),
                "./benchmarks/relay",
            ],
            cwd=ROOT,
            env=env,
            check=True,
        )
        for arm in ("exact", "related"):
            (BIN / arm).mkdir(exist_ok=True)
            shutil.copyfile(work / "relay", work / arm / "relay")
            (work / arm / "relay").chmod(0o755)
            for name in ("history.go.txt", "manager", "relay"):
                (work / arm / name).replace(BIN / arm / name)


if __name__ == "__main__":
    main()
