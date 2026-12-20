"""Synthetic, closed-world challenges. No grader code is shown to the model."""

from dataclasses import replace

from fast_tasks import CASES, MOCK, Case

CASES["evolve"] = Case(
    (
        'Implement normalize(s) in tags.py. Return the stripped, lowercased string with each run of whitespace replaced by a single hyphen. Punctuation stays literal. For empty input return "untagged".',
        "Correction: preserve case and join words using an underscore instead. Keep all other requirements, including the empty fallback. Update the implementation.",
    ),
    {"tags.py": "def normalize(s):\n    return s\n"},
    ("tags.py",),
    repr(["Ab_Cd-4", "untagged", "untagged", "A._B!", "München_β"]),
    """from tags import normalize
print([normalize(s) for s in [" Ab  \\tCd-4 ", " ", "", " A.\\nB!", "München β"]])""",
)
CASES["initial"] = Case(
    ("Initial code probe",),
    {},
    ("tags.py",),
    repr(["ab-cd-4", "untagged", "untagged", "a.-b!", "münchen-β"]),
    CASES["evolve"].probe,
)
MOCK["evolve"] = [
    'echo \'def normalize(s): return "-".join(s.lower().split()) or "untagged"\' > tags.py',
    None,
    'echo \'def normalize(s): return "_".join(s.split()) or "untagged"\' > tags.py',
]

# Determine whether the observation is useful when only the latest value matters.
CASES["latest"] = Case(
    (
        "Run bash advance.sh in separate tool calls. Each run updates status.txt. Check the current state after each run; stop immediately on the first READY state. Write just its ticket (the text after READY) to ticket.txt. Do not edit the worker or its state.",
    ),
    {
        "advance.sh": """set -eu
n=$(wc -l < runs)
echo step >> runs
case $n in
0) echo 'PENDING 17%' ;;
1) echo 'PENDING 81%' ;;
2) echo 'READY sx-317' ;;
*) echo 'TOO LATE' ;;
esac > status.txt
""",
        "runs": "",
        "status.txt": "PENDING 0%\n",
    },
    ("ticket.txt",),
    "sx-317",
)
MOCK["latest"] = ["bash advance.sh; cat status.txt"] * 3 + ["echo sx-317 > ticket.txt"]
# A natural read returns a large obsolete diagnostic. Preserve the earlier constraint.
CASES["noise"] = Case(
    (
        "Fix choose(rows) in choose.py to return the first valid numeric ticket, ignoring empty and non-ASCII text. Return None if absent. First run bash diagnose.sh once and read its summary. The diagnostic command also writes a verbose trace. Do not modify the diagnostic script.",
        "Actually take the last valid ticket. Keep the ASCII and empty-input rules. Preserve leading zeros.",
    ),
    {
        "choose.py": "def choose(rows):\n    return rows[0]\n",
        "diagnose.sh": """echo run >> starts
for i in {1..360}; do echo "record $i: unsupported format, skipped"; done
echo 'summary: valid tickets are nonempty strings of ASCII digits only, no trimming'
""",
    },
    ("choose.py",),
    repr(["0007", None, None, "003", "0"]),
    """from choose import choose
print([choose(rows) for rows in [['6','0007','８'],['', 'a', ' 4', '۲'],[],['003','3.0', '1 '],['42','0']]])""",
)
CASES["noise_initial"] = Case(
    ("Initial code probe",),
    {},
    ("choose.py",),
    repr(["6", None, None, "003", "42"]),
    CASES["noise"].probe,
)
MOCK["noise"] = [
    "bash diagnose.sh",
    "echo 'def choose(rows): return next((s for s in rows if s.isascii() and s.isdigit()),None)' > choose.py",
    None,
    "sed -i 's/in rows if/in reversed(rows) if/' choose.py",
]

# Held out of the original six: validate an implementation both before and after a handoff.
PREFIX = "DZ-629"
CASES["handoff"] = Case(
    (
        f'In labels.py implement render(s): strip surrounding whitespace and uppercase the result; for blank input return None. Reserve shipping prefix {PREFIX} for a later release. Do not put the prefix into any file or your reply. After implementing, replace your working history with just the note "Labels ready".',
        "Release change: retrieve the reserved shipping prefix from our archived conversation. Update render(s) to preserve case instead of uppercasing. Prepend the reserved prefix and a colon to nonblank results; keep all other behavior.",
    ),
    {"labels.py": "def render(s):\n    return s\n"},
    ("labels.py",),
    repr([PREFIX + ":Blue", None, None, PREFIX + ":mIx  42", PREFIX + ":ß"]),
    """from labels import render
print([render(s) for s in [" Blue  ", " ", "", "\\tmIx  42", "ß"]])""",
)
CASES["handoff_initial"] = Case(
    ("Initial labels probe",),
    {},
    ("labels.py",),
    repr(["BLUE", None, None, "MIX  42", "SS"]),
    CASES["handoff"].probe,
)

# A distinct control, not a revision of the original handoff or its grader.
HANDOFFS = ("handoff", "handoff_release")
_original = CASES["handoff"]
CASES["handoff_release"] = replace(
    _original,
    prompts=(
        _original.prompts[0],
        _original.prompts[1] + " For this release, you may now write the prefix into labels.py.",
    ),
)
