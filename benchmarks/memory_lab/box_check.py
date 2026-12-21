"""Read both startup requests inside a throwaway copy of the RStan image. No inference."""

import asyncio
import json
import uuid

import fast
import run
from fast_tasks import CASES, Case


async def capture(work, *, large=False):
    image = "alexgshaw/rstan-to-pystan:20251031"
    container = "manager-box-" + uuid.uuid4().hex[:12]
    requests = []

    class Capture:
        calls = 0

        async def exchange(self, client, request):
            self.calls += 1
            requests.append(request)
            return {
                "id": "check",
                "model": fast.MODEL,
                "choices": [
                    {
                        "index": 0,
                        "message": {"role": "assistant", "content": "done"},
                        "finish_reason": "stop",
                    }
                ],
            }

    CASES["snapshot"] = Case(("Describe this workspace.",), {}, (), "")
    await fast.command(
        "run",
        "--rm",
        "--pull=never",
        "-d",
        "--name",
        container,
        "--network",
        "none",
        "--cpus",
        "4",
        "--memory",
        str(run.RSTAN_LARGE_BYTES) if large else "8g",
        *(["--memory-swap", str(run.RSTAN_LARGE_BYTES)] if large else []),
        "--cap-drop",
        "ALL",
        "--security-opt",
        "no-new-privileges",
        "--tmpfs",
        "/opt/fast:rw,exec,size=64m",
        "--entrypoint",
        "/bin/sleep",
        image,
        "60",
    )
    try:
        for binary in (work / "control", work / "linux-arm64/manager"):
            for source, name in [(work / "relay", "relay"), (binary, "manager")]:
                await fast.command(
                    "exec",
                    "-i",
                    container,
                    "sh",
                    "-c",
                    f"rm -f /opt/fast/{name} && cat >/opt/fast/{name} && chmod 555 /opt/fast/{name}",
                    data=source.read_bytes(),
                )
            await asyncio.wait_for(fast.drive(container, work, "snapshot", Capture(), None, {}), 15)
    finally:
        await fast.command("rm", "-f", container)
        del CASES["snapshot"]
    control, visible = requests
    if control["tools"] != visible["tools"] or control["messages"][0] != visible["messages"][0]:
        raise ValueError("prompt or interface mismatch")

    def snapshot(request):
        (text,) = [
            m["content"]
            for m in request["messages"]
            if "Initial workspace snapshot" in str(m.get("content"))
        ]
        if isinstance(text, list):
            text = text[0]["text"]
        return json.JSONDecoder().raw_decode(text[text.index("{") :])[0]

    a, b = snapshot(control), snapshot(visible)
    box = b.pop("box")
    if (
        a != b
        or box.get("memory_limit") != ("29.8 GiB" if large else "8 GiB")
        or (large and box.get("swap_limit") != "0 B")
        or box.get("cpu_quota") != 4
        or box.get("bash_arch") != "amd64"
    ):
        raise ValueError("mismatched RStan workspace or incorrect limits")
    print("Matched startup; added only:", json.dumps(box), flush=True)
