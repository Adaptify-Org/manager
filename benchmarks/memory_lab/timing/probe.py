"""Measure event availability vs Bash return for the same execution. No inference."""

import asyncio
import fcntl
import json
import os
import subprocess
import tempfile
import uuid
from pathlib import Path

import fast
from context_compare import require
from memory_lab.build import DIRECT, HERE, ROOT
from memory_lab.cases import PRESSURE
from memory_lab.evaluate import LIMITS, NOTICE

PROBE = HERE / "timing/early_linux_test.go.in"
DELIVERY = HERE / "timing/delivery_linux_test.go.in"
EXPECTED = {
    "success": (0, "exit=0\nfine"),
    "manual-kill": (0, "exit=-1\n"),
    "timeout": (0, "timeout=1s\nstarting"),
    "held-pipeline": (1, "timeout=3s\n"),
    "launch-other": (0, "exit=0\nstarted"),
    "other-worker": (1, "exit=7\ncompleted"),
    "no-stale-notice": (0, "exit=0\nclean"),
}


def audit(rows):
    require([row["Case"] for row in rows] == list(EXPECTED), "unexpected test coverage")
    for row in rows:
        count, output = EXPECTED[row["Case"]]
        require(row["KillDelta"] == count and row["Output"] == output, f"unexpected result: {row}")
        require(row["EarlyNotice"] == (NOTICE if count else ""), "notice mismatch")
        if count:
            require(
                row["EarlyMS"] is not None and 0 <= row["EarlyMS"] < row["ReturnMS"],
                "event not early",
            )
        else:
            require(row["EarlyMS"] is None, "unexpected notification")
        if output.startswith("timeout="):
            require(row["ReturnMS"] >= int(output[8]) * 1000, "command deadline shortened")


async def measure(binary, folder):
    name = "manager-memory-timing-" + uuid.uuid4().hex[:12]
    await fast.command(
        "run",
        "-d",
        "--pull=never",
        "--name",
        name,
        *LIMITS,
        "--tmpfs",
        "/opt/lab:rw,exec,mode=755,size=96m",
        fast.IMAGE,
        "sleep",
        "60",
    )
    try:
        await fast.command(
            "exec",
            "-i",
            "-u",
            "0",
            name,
            "sh",
            "-c",
            "cat > /opt/lab/test && chmod 555 /opt/lab/test",
            data=binary.read_bytes(),
        )
        await fast.command(
            "exec", "-i", name, "sh", "-c", "cat > pressure.py", data=PRESSURE.encode()
        )
        raw = await fast.command(
            "exec",
            name,
            "/opt/lab/test",
            "-test.run=^TestMemory(Timing|Delivery)$",
            "-test.v",
            "-test.timeout=25s",
            timeout=30,
        )
        (folder / "trace.txt").write_bytes(raw)
        rows = [json.loads(line[7:]) for line in raw.splitlines() if line.startswith(b"TIMING ")]
        audit(rows)
        delivery = [
            json.loads(line[9:]) for line in raw.splitlines() if line.startswith(b"DELIVERY ")
        ]
        require(len(delivery) == 4, "incomplete scripted model test")
        for key in ("held-pipeline", "other-worker"):
            regular, early = [d for d in delivery if d["case"] == key]
            require(
                not regular["early"]
                and early["early"]
                and regular["final"] == early["final"] == EXPECTED[key][1],
                "different command outcome",
            )
            require(
                early["model_notice_ms"] < regular["model_notice_ms"]
                and early["model_notice_ms"] < early["joined_ms"],
                "notice not early",
            )
        print(delivery, flush=True)
        return {"timing": rows, "delivery": delivery}
    finally:
        await fast.command("rm", "-f", name)


async def run(work):
    fast.docker()
    os.environ["DOCKER_DEFAULT_PLATFORM"] = "linux/arm64"
    if (await fast.command("ps", "-q")).strip():
        raise SystemExit("Benchmark Docker profile is busy.")
    overlay = work / "overlay.json"
    overlay.write_text(
        json.dumps(
            {
                "Replace": {
                    str(DIRECT / "lab_memory.go"): str(HERE / "events.go.in"),
                    str(DIRECT / "lab_timing_linux_test.go"): str(PROBE),
                    str(DIRECT / "lab_delivery_linux_test.go"): str(DELIVERY),
                }
            }
        )
    )
    binary = work / "timing.test"
    await asyncio.to_thread(
        subprocess.run,
        [
            "go",
            "test",
            "-c",
            "-trimpath",
            "-mod=readonly",
            "-overlay",
            str(overlay),
            "-o",
            str(binary),
            "./internal/direct",
        ],
        cwd=ROOT,
        env=dict(os.environ, GOOS="linux", GOARCH="arm64", CGO_ENABLED="0"),
        check=True,
    )
    folder = fast.ROOT / "results" / ("memory-timing-" + uuid.uuid4().hex[:8])
    folder.mkdir(mode=0o700)
    print(folder, flush=True)
    inputs = [
        Path(__file__),
        PROBE,
        DELIVERY,
        DIRECT / "engine.go",
        DIRECT / "engine_test.go",
        HERE / "events.go.in",
        HERE / "cases.py",
        DIRECT / "local.go",
        fast.ROOT / "fast.py",
    ]
    plan = {
        "test_binary": fast.digest(binary),
        "image": fast.IMAGE,
        "limits": LIMITS,
        "files": {str(f.resolve().relative_to(ROOT)): fast.digest(f) for f in inputs},
    }
    (folder / "plan.json").write_text(json.dumps(plan, indent=2) + "\n")
    results = []
    for n in range(3):
        out = folder / str(n + 1)
        out.mkdir()
        rows = await measure(binary, out)
        results.append(rows)
        print(
            [(r["Case"], r["EarlyMS"], r["ReturnMS"]) for r in rows["timing"] if r["KillDelta"]],
            flush=True,
        )
    (folder / "audit.json").write_text(json.dumps(results, indent=2) + "\n")


if __name__ == "__main__":
    os.umask(0o077)
    cache = fast.ROOT / ".cache"
    cache.mkdir(exist_ok=True)
    with (cache / "fast.lock").open("a") as lock, tempfile.TemporaryDirectory(dir=cache) as tmp:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        asyncio.run(run(Path(tmp).resolve()))
