"""Replay only text already visible to the model, not the original unbounded streams."""

import json
import os
import subprocess
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
JOBS = {
    "20261218-113041-932316-smoke": 9,
    "20261218-140406-944707-smoke": 3,
    "20261218T151400-848124Z-fast": 7,
}


def main():
    rows = []
    for job, expected in JOBS.items():
        files = sorted((HERE.parent / "results" / job).glob("**/trajectory.json"))
        if len(files) != expected:
            raise SystemExit(
                f"Expected {expected} recorded trajectories in {job}, found {len(files)}"
            )
        for path in files:
            doc = json.loads(path.read_text())
            for step in doc["steps"]:
                for result in step.get("observation", {}).get("results", []):
                    if isinstance(result["content"], str):
                        rows.append(result["content"])
    if len(rows) != 184:
        raise SystemExit("Unexpected sample count")
    direct = ROOT / "internal/direct"
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        contents = work / "observations.json"
        contents.write_text(json.dumps(rows))
        overlay = work / "overlay.json"
        overlay.write_text(
            json.dumps(
                {
                    "Replace": {
                        str(direct / ("lab_" + name + ".go")): str(HERE / (name + ".go.in"))
                        for name in ["replay_test"]
                    }
                }
            )
        )
        subprocess.run(
            [
                "go",
                "test",
                "-count=1",
                "-v",
                "-mod=readonly",
                "-overlay",
                str(overlay),
                "-run",
                "^TestPreviewSavedObservations$",
                "./internal/direct",
            ],
            cwd=ROOT,
            env=dict(os.environ, LAB_OBSERVATIONS=str(contents), GOPROXY="off"),
            check=True,
        )


if __name__ == "__main__":
    main()
