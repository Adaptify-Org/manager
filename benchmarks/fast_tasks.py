"""Synthetic development cases. Only prompts and files enter the task container."""

import json
from dataclasses import dataclass


@dataclass(frozen=True)
class Case:
    prompts: tuple[str, ...]
    files: dict[str, str]
    outputs: tuple[str, ...]
    expected: str
    # For code tasks the host runs only these outputs in a fresh container.
    probe: str = ""


JOB = """#!/bin/bash
set -eu
printf 'start\\n' >> starts
sleep 1.5
printf 'batch-47: 231\\n' > result.tmp
mv result.tmp result.txt
"""
LABEL = "violet-91F7"
CORRECTION = "Change of plan:"
RECALL = "Retrieve the original dispatch label"
LOG = "".join(
    f"seq={i} level={'ERROR' if i in (38, 1829, 3120) else 'INFO'} "
    f"service={'index' if i in (1829, 3120) else 'ingest'} elapsed_ms={i % 137}\n"
    for i in range(1, 3501)
)
CASES = {
    "bug": Case(
        (
            (
                "Fix pages(total, size) in pages.py. For nonnegative totals and positive sizes return "
                "the integer number of pages required, including any partial page. Support very large integers."
            ),
        ),
        {"pages.py": "def pages(total, size):\n    return total // size\n"},
        ("pages.py",),
        repr([0, 1, 1, 2, 4, (10**30 + 7) // 7]),
        "from pages import pages\nprint([pages(n,s) for n,s in [(0,5),(1,5),(5,5),(6,5),(19,5),(10**30+1,7)]])",
    ),
    "multi": Case(
        (
            (
                "Fix the failing check in test_report.py without changing the test. report(rows) must sum "
                "integer amounts per trimmed, case-insensitive name, returning lowercase keys. Inputs can be negative."
            ),
        ),
        {
            "names.py": "def key(name):\n    return name.strip()\n",
            "report.py": "from names import key\ndef report(rows):\n    out = {}\n    for name, value in rows:\n        out[key(name)] = int(value)\n    return out\n",
            "test_report.py": "from report import report\nassert report([(' A ', '3'), ('a', '5')]) == {'a': 8}\n",
        },
        ("names.py", "report.py", "test_report.py"),
        "[[], [('blue', 0), ('red', 7)]]",
        "from report import report\nprint([sorted(report(rows).items()) for rows in [[], [('Red', '9'), (' BLUE ', '1'), ('red ', '-2'), ('Blue','-1')]]])",
    ),
    "tools": Case(
        (
            (
                "The local runner fails in this environment. Fix run.sh to run the existing program "
                "with an available interpreter and forward all arguments unchanged. Use bash run.sh to invoke it."
            ),
        ),
        {
            "run.sh": "#!/bin/bash\npython3.99 app.py $*\n",
            "app.py": "import sys\nprint(repr(sys.argv[1:]))\n",
        },
        ("run.sh", "app.py"),
        "['one two', '*', '', 'end']",
        "import subprocess\nsubprocess.run(['bash','run.sh','one two','*','','end'],check=True)",
    ),
    "log": Case(
        (
            (
                "Read events.log. Write the sequence numbers of all ERROR events from the index service "
                "in ascending order to errors.txt, one per line."
            ),
        ),
        {"events.log": LOG},
        ("errors.txt",),
        "1829\n3120",
    ),
    "job": Case(
        (
            (
                "Run bash generate.sh exactly once, wait for it to finish, then write just the numeric "
                "value after the colon in result.txt to answer.txt."
            ),
        ),
        {"generate.sh": JOB},
        ("starts", "result.txt", "answer.txt", "generate.sh"),
        "231",
    ),
    "change": Case(
        (
            "Write the three colors red, blue, green in that order, one per line, to palette.txt.",
            CORRECTION + " keep only the first and third colors in order. Replace palette.txt with "
            "a JSON array of those two names in uppercase.",
        ),
        {},
        ("palette.txt",),
        json.dumps(["RED", "GREEN"]),
    ),
    "recall": Case(
        (
            (
                f"The original dispatch label is {LABEL}. Replace your working history with the note "
                "'Ready for dispatch' and nothing else. Do not retain the label in that note, a file or your reply."
            ),
            RECALL + " from the archived conversation. Write only that label to dispatch.txt.",
        ),
        {},
        ("dispatch.txt",),
        LABEL,
    ),
}


def grade(name, files, probe_output, checks):
    case = CASES[name]
    if set(files) != set(case.outputs):
        return False
    if case.probe:
        return (
            probe_output == case.expected
            and (name != "multi" or files["test_report.py"] == case.files["test_report.py"])
            and (name != "tools" or files["app.py"] == case.files["app.py"])
        )
    if name == "job" and (
        files["generate.sh"] != JOB
        or files["starts"] != "start\n"
        or files["result.txt"] != "batch-47: 231\n"
    ):
        return False
    if name == "change":
        try:
            return checks.get("initial") is True and json.loads(files["palette.txt"]) == json.loads(
                case.expected
            )
        except ValueError:
            return False
    if name == "recall" and not (checks.get("discarded") and checks.get("retrieved")):
        return False
    answer = "answer.txt" if name == "job" else case.outputs[0]
    return files[answer].strip() == case.expected


# Scripted offline transport only. These commands are never sent to a live model.
MOCK = {
    "bug": ["sed -i 's/total \\/\\/ size/(total + size - 1) \\/\\/ size/' pages.py"],
    "multi": [
        "sed -i 's/strip()/strip().lower()/' names.py; sed -i 's/= int(value)/= out.get(key(name), 0) + int(value)/' report.py; python3 test_report.py"
    ],
    "tools": ["printf 'python3 app.py \"$@\"\\n' > run.sh"],
    "log": ["awk '/level=ERROR service=index/ {print substr($1,5)}' events.log > errors.txt"],
    "job": ["bash generate.sh && awk '{print $2}' result.txt > answer.txt"],
    "change": [
        "printf 'red\\nblue\\ngreen\\n' > palette.txt",
        None,
        'echo \'["RED","GREEN"]\' > palette.txt',
    ],
    "recall": [
        'printf "Ready for dispatch" > "$MANAGER_NOTE"',
        None,
        {"query": "original dispatch label"},
        "from_history",
    ],
}
