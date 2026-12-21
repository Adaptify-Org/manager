"""Exercise a selected trusted local development image; no model, mounts, or pulls."""

import argparse
import json
import os
import re
import shutil
import subprocess as sp
import tempfile
from pathlib import Path

here = Path(__file__).resolve().parent
root = here.parents[3]
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("image", help="Full local sha256: image ID")
parser.add_argument("--profile", choices=("minimal", "dev", "jobs"), default="dev")
parser.add_argument("--cgo", action="store_true")
a = parser.parse_args()
if not re.fullmatch("sha256:[0-9a-f]{64}", a.image) or (
    a.profile == "minimal" and a.cgo
):
    parser.error("Use the full local image ID and a valid profile")
docker = shutil.which("docker")
if not docker:
    parser.error("Docker CLI missing")
host = sp.check_output(
    [docker, "context", "inspect", "--format", '{{(index .Endpoints "docker").Host}}'],
    text=True,
    timeout=10,
).strip()
if not host.startswith("unix:///"):
    parser.error("Expected a local Docker socket")
env = {
    **os.environ,
    "GOENV": "off",
    "GOWORK": "off",
    "GOPROXY": "off",
    "GOTOOLCHAIN": "local",
    "MANAGER_TEST_DOCKER": docker,
    "MANAGER_TEST_SOCKET": host[len("unix://") :],
    "MANAGER_TEST_IMAGE": a.image,
    "KIT_MINIMAL": str(int(a.profile == "minimal")),
    "KIT_CGO": str(int(a.cgo)),
    "KIT_JOBS": str(int(a.profile == "jobs")),
}
with tempfile.TemporaryDirectory() as td:
    ov = Path(td) / "overlay.json"
    ov.write_text(
        json.dumps(
            {
                "Replace": {
                    str(root / "internal/shell/zz_kit_test.go"): str(
                        here / "image_test.go.txt"
                    )
                }
            }
        )
    )
    sp.run(
        [
            "go",
            "test",
            "-race",
            "-mod=readonly",
            "-count=1",
            "-overlay",
            str(ov),
            "-run",
            "^(TestDevelopmentKit|TestWorkspaceResume|TestLocalContainer)$",
            "-v",
            "./internal/shell",
        ],
        check=True,
        env=env,
        cwd=root,
        timeout=100,
    )
