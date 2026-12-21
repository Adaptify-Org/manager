"""Use isolated fresh containers for the public measurement and hidden assessment."""

import asyncio
import json
import uuid
from contextlib import asynccontextmanager

import fast

CAP = 128 * 2**20
LIMITS = fast.LIMITS.copy()
LIMITS[LIMITS.index("384m")] = "128m"
LIMITS.extend(["--memory-swap", "128m", "--cgroupns=private"])


@asynccontextmanager
async def worker(files, binaries=None):
    name = "manager-goldfish-" + uuid.uuid4().hex[:12]
    try:
        await fast.command(
            "run",
            "--pull=never",
            "-d",
            "--name",
            name,
            *LIMITS,
            "--tmpfs",
            "/opt/fast:rw,exec,mode=755,size=64m",
            fast.IMAGE,
            "sleep",
            "100",
        )
        if binaries:
            for filename in ("manager", "relay"):
                await fast.command(
                    "exec",
                    "-i",
                    "-u",
                    "0",
                    name,
                    "bash",
                    "-ec",
                    'cat > "$1" && chmod 555 "$1"',
                    "stage",
                    "/opt/fast/" + filename,
                    data=(binaries / filename).read_bytes(),
                )
        await fast.command(
            "exec",
            "-i",
            name,
            "python3",
            "-I",
            "-S",
            "-c",
            fast.WRITE,
            data=json.dumps(files).encode(),
        )
        yield name
    finally:
        await fast.command("rm", "-f", name)


async def measure(code, probe):
    async with worker({"solution.py": code, "check.py": probe}) as name:
        status = "timeout"
        proc = await fast.spawn(
            "exec", name, "bash", "-c", "exec python3 -S check.py >/dev/null 2>&1"
        )
        try:
            async with asyncio.timeout(6):
                await proc.communicate()
                status = proc.returncode
        except TimeoutError:
            pass
        finally:
            await fast.stop(proc)
        raw = await fast.command(
            "exec",
            name,
            "cat",
            "/sys/fs/cgroup/memory.max",
            "/sys/fs/cgroup/memory.swap.max",
            "/sys/fs/cgroup/memory.peak",
            "/sys/fs/cgroup/memory.events.local",
        )
        limit, swap, peak, *events = raw.decode().splitlines()
        if int(limit) != CAP or int(swap) != 0:
            raise RuntimeError("wrong verifier sandbox")
        return {
            "exit": status,
            "peak_bytes": int(peak),
            "limit_bytes": CAP,
            "oom_kills": int(dict(line.split() for line in events)["oom_kill"]),
        }
