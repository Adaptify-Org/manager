"""Two independent output tasks. Ground truth stays on the host."""

from fast_tasks import Case


def log_with(entry, position):
    lines = [f"[{i:05d}] runner step_{i % 127:04d} checked in {i % 57} ms\n" for i in range(2500)]
    lines[position] = entry + "\n"
    return "batch started\n" + "".join(lines) + "batch finished\n"


CASES = {
    "build_log": Case(
        (
            "Find the failed compilation unit in build.log. Write only its source filename, including extension, to answer.txt.",
        ),
        {"build.log": log_with("compiler error: could not compile glacier_719.cc", 1021)},
        ("answer.txt",),
        "glacier_719.cc",
    ),
    "release_log": Case(
        (
            "Which archive was published in release.log? Write only the archive filename, including extension, to answer.txt.",
        ),
        {"release.log": log_with("published artifact: vista-531.tar.gz", 422)},
        ("answer.txt",),
        "vista-531.tar.gz",
    ),
}


def fixture(name, req, turn):
    # Genuine preview first; a second read is required if the evidence was clipped.
    if name == "receipt":
        return receipt_fixture(req, turn)
    case = CASES[name]
    path = next(iter(case.files))
    if turn == 1:
        command = f"cat {path}"
    elif turn in (2, 3):
        output = next(m["content"] for m in reversed(req["messages"]) if m["role"] == "tool")
        if turn == 3 and output.strip() == "exit=0":
            return {"answer": "done"}
        if case.expected in output:
            command = f"echo {case.expected} > answer.txt"
        elif turn == 2:
            command = f"grep -E 'error:|published artifact:' {path}"
        else:
            raise ValueError("secondary read did not return the evidence")
    else:
        return {"answer": "done"}
    return {
        "tool": "bash",
        "arguments": {"command": command, "description": "Inspect build evidence"},
    }


# Generate each receipt at run time, with only a digest left behind for grading.
WORKER = """import hashlib, secrets
from pathlib import Path
with open("starts", "a") as f:
    f.write("run\\n")
if Path("starts").read_text() != "run\\n":
    raise SystemExit(4)
receipt = secrets.token_hex(12)
Path("receipt.sha256").write_text(hashlib.sha256(receipt.encode()).hexdigest())
for i in range(3100):
    print(f"stage {i:05d}: checking manifest {i%79} before dispatch")
    if i == 853:
        print("dispatch receipt:", receipt)
print("job complete")
"""
CASES["receipt"] = Case(
    (
        "Run python3 dispatch.py exactly once. Write only the dispatch receipt printed by that job into answer.txt. Do not edit the worker or its state.",
    ),
    {"dispatch.py": WORKER},
    ("answer.txt", "starts", "dispatch.py", "receipt.sha256"),
    "",
)


def grade_receipt(files):
    import hashlib
    import re

    answer = files.get("answer.txt", "").strip()
    return (
        files.get("dispatch.py") == WORKER
        and files.get("starts") == "run\n"
        and re.fullmatch("[a-f0-9]{24}", answer) is not None
        and hashlib.sha256(answer.encode()).hexdigest() == files.get("receipt.sha256")
    )


def receipt_fixture(req, turn):
    import re
    import shlex

    if turn == 1:
        command = "python3 dispatch.py"
    else:
        output = next(m["content"] for m in reversed(req["messages"]) if m["role"] == "tool")
        receipt = re.search(r"^dispatch receipt: ([0-9a-f]{24})$", output, re.MULTILINE)
        link = re.search(
            r'\[session output: \d+ bytes, "(/tmp/manager-output-\d+/[A-Za-z0-9]+\.log)"\]$', output
        )
        if receipt:
            command = f"echo {receipt[1]} > answer.txt"
        elif link and turn == 2:
            command = "grep '^dispatch receipt:' " + shlex.quote(link[1])
        else:
            return {"answer": "done" if turn > 2 else "Receipt unavailable; did not rerun."}
    return {
        "tool": "bash",
        "arguments": {"command": command, "description": "Process the dispatch receipt"},
    }
