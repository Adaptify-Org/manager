"""Run the memory-event and optional box overlays against RStan or a free fixture."""

import argparse
import asyncio
import fcntl
import hashlib
import os
import subprocess
import tempfile
from pathlib import Path

import manager_agent
import run
from memory_lab.build import DIRECT, HERE, build

# Same Go source as the December 19 smoke, before the independent grep fallback change.
REFERENCE = "20261219-161733-514400-smoke"
BASE = "ca46558255e9ecce7b806d8b38c438e18191e6a5c3d750e530941d20631780c8"
CANDIDATE = "ae8ed15e812121aedf3613901832b34467a5542bcaf4aeed0fcb0f74ce2f0453"
RELAY = "2a870a8cdb80eb9a2cd23b9aad7d7aaf011b6819670ef01e71609c0ace1b6368"
EVENTS = "f4806eee22a1a1e73381997e22770f8ba96646d10ac76c300ba1001af5422252"
COMMIT = "d49e28f1e4ddd13d289e85a5f312a66750951932"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def stage(work):
    src = DIRECT / "orientation.go"
    text = src.read_text()
    if "// Advertise grep only as a fallback;" in text:
        start = text.index("\t\t// Advertise grep only as a fallback;")
        end = text.index("\t\tif _, err := exec.LookPath", start)
        text = (text[:start] + text[end:]).replace('\t"slices"\n', "")
    snapshot = work / "orientation.txt"
    snapshot.write_text(text)
    if (
        digest(HERE / "events.go.in") != EVENTS
        or run.DATA["terminal-bench-2.1"]["commit"] != COMMIT
    ):
        raise SystemExit("Event overlay or task revision changed. No trials started.")
    build(work, base_overlay={str(src): str(snapshot)})
    if digest(work / "current/manager") != BASE or digest(work / "events/relay") != RELAY:
        raise SystemExit(
            "Reference Manager or relay does not match the previous smoke. No trials started."
        )
    candidate = digest(work / "events/manager")
    if candidate != CANDIDATE:
        raise SystemExit("Memory-event binary differs from the tested fixture. No trials started.")
    (work / "events").rename(work / "linux-arm64")
    print(
        f"RStan memory-event overlay {candidate[:16]} · matched control {BASE[:16]} · relay {RELAY[:16]}",
        flush=True,
    )
    return {
        "name": "rstan-memory",
        "reference_job": REFERENCE,
        "reference_manager": BASE,
        "manager": candidate,
        "relay": RELAY,
        "events_source": EVENTS,
    }


def stage_box(work):
    import json

    if (
        digest(HERE / "events.go.in") != EVENTS
        or run.DATA["terminal-bench-2.1"]["commit"] != COMMIT
    ):
        raise SystemExit("Event overlay or task revision changed. No trials started.")
    build(work)
    src = DIRECT / "orientation.go"
    text = src.read_text()
    if text.count('`json:"box"`') != 1:
        raise SystemExit("Box snapshot binding changed. No trials started.")
    hidden = work / "hidden.txt"
    hidden.write_text(text.replace('`json:"box"`', '`json:"-"`'))
    overlay = work / "overlay.json"
    patch = json.loads(overlay.read_text())
    patch["Replace"][str(src)] = str(hidden)
    overlay.write_text(json.dumps(patch))
    control = work / "control"
    subprocess.run(
        [
            "go",
            "build",
            "-trimpath",
            "-mod=readonly",
            "-overlay",
            str(overlay),
            "-o",
            str(control),
            "./cmd/manager",
        ],
        env=dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0"),
        cwd=run.ROOT.parent,
        check=True,
    )
    candidate = digest(work / "events/manager")
    reference = digest(control)
    if reference == candidate:
        raise SystemExit("Box control and candidate identical. No trials started.")
    (work / "events").rename(work / "linux-arm64")
    print(
        f"RStan box + memory events {candidate[:16]} · matched control {reference[:16]}", flush=True
    )
    return {
        "name": "rstan-box",
        "control_manager": reference,
        "manager": candidate,
        "relay": digest(work / "relay"),
        "events_source": EVENTS,
        "orientation": digest(src),
        "box_linux": digest(DIRECT / "box_linux.go"),
        "box": digest(DIRECT / "box.go"),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="free Harbor mock fixture only")
    parser.add_argument(
        "--box", action="store_true", help="test startup box data with the memory notice"
    )
    parser.add_argument("--large", action="store_true", help="separate 32 GB box experiment")
    options = parser.parse_args()
    if options.large and not options.box:
        parser.error("--large requires --box")
    check = options.check
    os.umask(0o077)
    token = os.environ.pop("HLB_TOKEN", None)
    cache = run.ROOT / ".cache"
    cache.mkdir(exist_ok=True)
    with (cache / "fast.lock").open("a") as lock, tempfile.TemporaryDirectory(dir=cache) as tmp:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit("Another experiment is running. No trials started.") from None
        work = Path(tmp).resolve()
        plan = stage_box(work) if options.box else stage(work)
        run.docker()
        if subprocess.check_output(["docker", "ps", "-q"]).strip():
            raise SystemExit("Benchmark Docker profile is busy. No trials started.")
        if options.large:
            total = int(subprocess.check_output(["docker", "info", "--format", "{{.MemTotal}}"]))
            if total < run.RSTAN_LARGE_BYTES + 2**30:
                raise SystemExit(
                    "32 GB experiment requires a larger Docker VM (34 GiB recommended)."
                )
            plan.update(name="rstan-32gb", memory_bytes=run.RSTAN_LARGE_BYTES, official=False)
        if options.box:
            from memory_lab.box_check import capture

            asyncio.run(capture(work, large=options.large))
        original = manager_agent.BIN
        manager_agent.BIN = work
        try:
            if token and not check:
                os.environ["HLB_TOKEN"] = token
            args = (
                ["check"]
                if check
                else ["smoke", "--task", "rstan-to-pystan", "--attempts", "3", "--interactive"]
            )
            asyncio.run(run.main(args, experiment=plan))
        finally:
            manager_agent.BIN = original
            manager_agent.provider_key = None
            os.environ.pop("HLB_TOKEN", None)


if __name__ == "__main__":
    main()
