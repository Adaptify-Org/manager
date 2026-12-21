"""Harbor 0.24.0 Docker adapter. The provider key stays in the host process."""

import asyncio
import hashlib
import json
import math
import re
import shlex
import sys
import time
from contextlib import suppress
from email.utils import parsedate_to_datetime
from pathlib import Path

import httpx
from harbor.agents.base import BaseAgent
from harbor.agents.installed.base import NonZeroAgentExitCodeError
from harbor.models.trajectories.trajectory import Trajectory

from setup_model import EFFORT, MAX_OUTPUT, MODEL

BIN = Path(__file__).parent / "bin"
# Populated by run.py, never serialized in the JobConfig or passed to Docker.
provider_key = None


# Exercise repeated JSON/tool-output allocations, not just process startup.
# The old two-call fixture missed heap corruption under x86 emulation.
MOCK_CALLS = 15
SHELL_TIMEOUT_S = 900

# Only live Harbor trials opt in. Short development screens have fixed request caps.
BACKOFF_429_S = (2, 4, 8, 16, 32)
MAX_429_WAIT_S = 120  # total scheduled sleep across a trial


def retry_after_seconds(value):
    """HTTP Retry-After is a minimum, either delay-seconds or an HTTP date."""
    value = value.strip()
    if not value:
        return 0
    if re.fullmatch(r"[0-9]+", value):
        digits = value.lstrip("0")
        # Never truncate an oversized minimum to a shorter sleep.
        return int(digits or "0") if len(digits) <= 9 else MAX_429_WAIT_S + 1
    try:
        date = parsedate_to_datetime(value)
        if date.tzinfo is not None:
            return max(0, math.ceil(date.timestamp() - time.time()))
    except (ValueError, OverflowError, OSError):
        pass
    return 0


def mock_reply(request, turn):
    if turn > MOCK_CALLS:
        raise ValueError("unexpected mock turn")
    if turn == 1:
        if not any(
            "Initial workspace snapshot" in str(m.get("content")) for m in request["messages"]
        ):
            raise ValueError("missing initial workspace snapshot")
        if not any(t["function"]["name"] == "history" for t in request["tools"]):
            raise ValueError("missing history tool")
    if turn == MOCK_CALLS - 2 and (
        any(m.get("tool_call_id") == "check-1" for m in request["messages"])
        or not any(
            m["role"] == "assistant" and m.get("content") == "fixture finding"
            for m in request["messages"]
        )
    ):
        raise ValueError("working context was not replaced")
    if turn > 1:
        expected = {
            MOCK_CALLS: "manager-ok",
            MOCK_CALLS - 1: '"kind":"edit"',
        }.get(turn, f"output-{turn - 1}:")
        if not any(
            m["role"] == "tool"
            and m.get("tool_call_id") == f"check-{turn - 1}"
            and expected in m["content"]
            for m in request["messages"]
        ):
            raise ValueError(f"missing tool output from mock turn {turn - 1}")
    if turn == MOCK_CALLS:
        message = {"role": "assistant", "content": "File written."}
    else:
        if not any(t["function"]["name"] == "bash" for t in request["tools"]):
            raise ValueError("missing Bash tool")
        command = (
            "echo manager-ok > /tmp/answer && cat /tmp/answer"
            if turn == MOCK_CALLS - 1
            else f"printf 'output-{turn}: %05d 0123456789abcdef\\n' {{1..420}}"
        )
        if turn == MOCK_CALLS - 3:
            command += '; printf "fixture finding" > "$MANAGER_NOTE"'
        function = {"name": "bash", "arguments": json.dumps({"command": command})}
        if turn == MOCK_CALLS - 2:
            function = {"name": "history", "arguments": json.dumps({"ref": "r1"})}
        message = {
            "role": "assistant",
            "content": "",
            "tool_calls": [
                {
                    "type": "function",
                    "id": f"check-{turn}",
                    "function": function,
                }
            ],
        }
    return {
        "id": "mock",
        "model": MODEL,
        "object": "chat.completion",
        "choices": [
            {
                "index": 0,
                "message": message,
                "finish_reason": "tool_calls" if turn < MOCK_CALLS else "stop",
            }
        ],
        "usage": {"prompt_tokens": 100, "completion_tokens": 10},
    }


class Meter:
    def __init__(
        self,
        agent,
        instruction,
        context,
        *,
        mock_provider=mock_reply,
        max_output=MAX_OUTPUT,
        retry_429=False,
        retry_budget=None,
    ):
        self.mock_provider = mock_provider
        self.max_output = max_output
        self.context = context
        self.steps = [{"step_id": 1, "source": "user", "message": instruction}]
        self.agent = agent
        self.calls = 0
        self.retry_429 = retry_429
        self.retry_budget = (
            retry_budget if retry_budget is not None else {"remaining": MAX_429_WAIT_S}
        )
        self.rate_limits = []
        self.total = {
            "prompt_tokens": 0,
            "completion_tokens": 0,
            "cached_tokens": 0,
            "cost_usd": 0.0,
        }

    async def _post(self, client, payload):
        # Resend only explicitly rejected requests. Transport errors are ambiguous:
        # the provider might already have accepted and billed the completion.
        delays = iter(BACKOFF_429_S)
        while True:
            response = await client.post(
                "https://router.huggingface.co/v1/chat/completions",
                headers={"Authorization": f"Bearer {provider_key}"},
                json=payload,
            )
            if response.status_code != 429 or not self.retry_429:
                return response

            event = {"call": self.calls, "delay_s": 0, "retried": False}
            self.rate_limits.append(event)
            self._metadata(self.calls - 1)
            delay = next(delays, None)
            if delay is None:
                return response
            delay = max(delay, retry_after_seconds(response.headers.get("Retry-After", "")))
            if delay > self.retry_budget["remaining"]:
                return response
            self.retry_budget["remaining"] -= delay
            event["delay_s"] = delay
            print(
                f"HTTP 429 on call {self.calls}; retrying in {delay}s", file=sys.stderr, flush=True
            )
            # Harbor cancels this relay at the original deadline, including during sleep.
            await asyncio.sleep(delay)
            event["retried"] = True

    def _metadata(self, completed):
        metadata = {"calls": completed, "mock": self.agent.mock}
        if self.rate_limits:
            metadata["rate_limits"] = self.rate_limits
        self.context.metadata = metadata

    async def exchange(self, client, request):
        # Only the pinned non-streaming model is available. Don't forward
        # arbitrary request fields, URLs or header values from the container.
        if (
            request["model"] != MODEL
            or request.get("reasoning_effort") != EFFORT
            or request.get("stream")
        ):
            raise ValueError("unexpected model, effort or streaming mode")
        self.calls += 1
        messages = request["messages"]
        previous = self.steps[-1]
        if previous.get("tool_calls"):
            ids = {c["tool_call_id"] for c in previous["tool_calls"]}
            results = [
                {"source_call_id": m["tool_call_id"], "content": m["content"]}
                for m in messages
                if m["role"] == "tool" and m["tool_call_id"] in ids
            ]
            if results:
                previous["observation"] = {"results": results}
        if self.agent.mock:
            reply = self.mock_provider(request, self.calls)
        else:
            if not provider_key:
                raise RuntimeError("missing benchmark token")
            payload = {
                k: request[k]
                for k in (
                    "model",
                    "messages",
                    "tools",
                    "reasoning_effort",
                )
                if k in request
            }
            payload["max_tokens"] = self.max_output
            response = await self._post(client, payload)
            if response.is_error:
                # Extract only a short machine-readable code; error messages can
                # echo arbitrary request content or credentials.
                try:
                    error = response.json().get("error", {})
                    code = str(error.get("code") or error.get("type") or "")
                except (ValueError, AttributeError):
                    code = ""
                if (
                    not re.fullmatch(r"[a-zA-Z0-9_-]{1,60}", code)
                    or provider_key in code
                    or code.startswith("hf_")
                ):
                    code = ""
                hint = {
                    400: "check model route and request parameters",
                    401: "check token",
                    402: "check inference credits",
                    403: "check inference permission",
                    429: "rate limited",
                }.get(response.status_code, "provider request failed")
                raise RuntimeError(f"HF {MODEL}: HTTP {response.status_code} {code} ({hint})")
            reply = response.json()
        message = reply["choices"][0]["message"]
        usage = reply.get("usage") or {}
        metrics = {
            "prompt_tokens": usage.get("prompt_tokens"),
            "completion_tokens": usage.get("completion_tokens"),
            "cached_tokens": (usage.get("prompt_tokens_details") or {}).get("cached_tokens"),
            "cost_usd": usage.get("cost") if isinstance(usage.get("cost"), (int, float)) else None,
        }
        for k, value in metrics.items():
            self.total[k] = (
                self.total[k] + value if value is not None and self.total[k] is not None else None
            )
        self.context.n_input_tokens = self.total["prompt_tokens"]
        self.context.n_output_tokens = self.total["completion_tokens"]
        self.context.n_cache_tokens = self.total["cached_tokens"]
        self.context.cost_usd = self.total["cost_usd"]
        self._metadata(self.calls)
        step = {
            "step_id": len(self.steps) + 1,
            "source": "agent",
            "model_name": MODEL,
            "reasoning_effort": EFFORT,
            "message": message.get("content") or "",
            "metrics": metrics,
        }
        calls = []
        for call in message.get("tool_calls") or []:
            fn = call["function"]
            try:
                args = json.loads(fn["arguments"])
            except (TypeError, ValueError):
                args = None
            calls.append(
                {
                    "tool_call_id": call["id"],
                    "function_name": fn["name"],
                    "arguments": args if isinstance(args, dict) else {"raw": fn["arguments"]},
                }
            )
        if calls:
            step["tool_calls"] = calls
        self.steps.append(step)
        return reply

    def save(self):
        trajectory = Trajectory(
            session_id=self.agent.session_id,
            agent={"name": "manager", "version": self.agent.version(), "model_name": MODEL},
            steps=self.steps,
            final_metrics={"total_" + k: v for k, v in self.total.items()},
        )
        (self.agent.logs_dir / "trajectory.json").write_text(
            trajectory.model_dump_json(exclude_none=True)
        )

    async def serve(self, proc):
        async with httpx.AsyncClient(timeout=600, trust_env=False) as client:
            while line := await proc.stdout.readline():
                reply = await self.exchange(client, json.loads(line))
                proc.stdin.write(json.dumps(reply, ensure_ascii=False).encode() + b"\n")
                await proc.stdin.drain()
        raise RuntimeError("container relay stopped unexpectedly")


class ManagerCrash(RuntimeError):
    """A runtime crash is not a normal agent exit, even with a reward file."""


def check_exit(status, log, calls):
    if status in (-11, -6, -4, -7, 132, 134, 135, 139) or (
        status == 2
        and re.search(
            r"^(?:runtime: |fatal error: |panic: |SIG(?:SEGV|BUS|ILL|ABRT))", log, re.MULTILINE
        )
    ):
        raise ManagerCrash(f"Manager crashed (exit {status}); see manager.log")
    if not calls:
        raise RuntimeError("No model calls; inspect manager.log")
    if status:
        raise NonZeroAgentExitCodeError(f"Manager exited {status}; see manager.log")


def manager_command(instruction):
    # Replace Harbor's bash -c shell rather than keeping a pipeline parent with
    # the task text in argv. Otherwise a tool's pkill -f can kill the launcher.
    # The short-lived producer exits before Manager finishes reading stdin.
    return (
        f"exec /tmp/manager harness --provider openai-chat --shell --ephemeral --effort {EFFORT} "
        f"--shell-timeout-s {SHELL_TIMEOUT_S} -p - < <(printf '%s' {shlex.quote(instruction)})"
    )


class ManagerAgent(BaseAgent):
    def __init__(self, *args, agent_arch, mock=False, expected_memory_bytes=None, **kwargs):
        super().__init__(*args, **kwargs)
        self.mock = mock
        self.expected_memory_bytes = expected_memory_bytes
        if agent_arch not in ("amd64", "arm64"):
            raise ValueError("unsupported agent architecture")
        self.bin_dir = BIN / f"linux-{agent_arch}"
        self.digest = hashlib.sha256((self.bin_dir / "manager").read_bytes()).hexdigest()

    @staticmethod
    def name():
        return "manager"

    def version(self):
        return self.digest[:16]

    async def setup(self, environment):
        if self.expected_memory_bytes is not None:
            limits = await environment.exec(
                command="cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/memory.swap.max",
                user="root",
            )
            if limits.return_code or (limits.stdout or "").split() != [
                str(self.expected_memory_bytes),
                "0",
            ]:
                raise RuntimeError("Wrong experimental memory or swap limit; refusing inference")
            (self.logs_dir / "memory-limits.txt").write_text(limits.stdout)
        for binary in ("manager", "relay"):
            await environment.upload_file(self.bin_dir / binary, "/tmp/" + binary)
        setup = await environment.exec(
            command="chmod 755 /tmp/manager /tmp/relay && test -x /bin/bash", user="root"
        )
        if setup.return_code:
            raise RuntimeError("Could not install Manager or find /bin/bash")

    async def run(self, instruction, environment, context):
        # Docker-only: Harbor has no public bidirectional exec API. Resolve
        # this trial's main service through its own pinned Compose project.
        ps = await environment._run_docker_compose_command(["ps", "-q", "main"])
        ids = re.findall(r"^[a-f0-9]{12,64}$", ps.stdout, re.MULTILINE)
        if len(ids) != 1:
            raise RuntimeError("expected one Harbor main container")
        factory = getattr(self, "meter_class", Meter)
        meter = factory(self, instruction, context, retry_429=not self.mock)
        proc = await asyncio.create_subprocess_exec(
            "docker",
            "exec",
            "-i",
            ids[0],
            "/tmp/relay",
            MODEL,
            stdin=asyncio.subprocess.PIPE,
            stdout=asyncio.subprocess.PIPE,
            limit=32 << 20,
        )
        tasks = []
        try:
            port = int(await asyncio.wait_for(proc.stdout.readline(), 15))
            manager = asyncio.create_task(
                environment.exec(
                    command=manager_command(instruction),
                    env={
                        "MANAGER_MODEL": MODEL,
                        "MANAGER_BASE_URL": f"http://127.0.0.1:{port}/v1",
                        "MANAGER_API_KEY": "local-relay",
                    },
                )
            )
            relay = asyncio.create_task(meter.serve(proc))
            tasks = [manager, relay]
            done, _ = await asyncio.wait(tasks, return_when=asyncio.FIRST_COMPLETED)
            if relay in done:
                await relay
            result = manager.result()
            log = (result.stdout or "") + (result.stderr or "")
            (self.logs_dir / "manager.log").write_text(log)
            check_exit(result.return_code, log, meter.calls)
        finally:
            for task in tasks:
                task.cancel()
            await asyncio.gather(*tasks, return_exceptions=True)
            with suppress(ProcessLookupError):
                proc.kill()
            await proc.communicate()
            meter.save()
