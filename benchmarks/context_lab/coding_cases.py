"""Coding controls for the optional shell-output file, not instructions for a live model."""

from fast_tasks import CASES, Case

SHORT = ("bug", "multi", "tools", "evolve", "noise")
TASKS = (*SHORT, "csv_report")

CHECK = """import csv, io
from report import total
failures = 0
for i in range(2600):
    row = [str(i), "credit", str(i + 2)]
    if i == 639:
        row = [str(i), "refund, corrected", "-12"]
    buf = io.StringIO()
    csv.writer(buf).writerow(row)
    try:
        result = total(buf.getvalue())
    except Exception as exc:
        result = type(exc).__name__
    if result != int(row[2]):
        print(f"row {i}: expected {row[2]}, got {result} for {row!r}")
        failures += 1
    else:
        print(f"row {i}: verified numeric amount")
print(f"checked 2600 rows; {failures} failures")
raise SystemExit(int(failures > 0))
"""


def register():
    CASES["csv_report"] = Case(
        (
            "Fix total(text) in report.py so it sums the signed integer amounts in the third column of headerless CSV records. Run python3 check.py to reproduce and verify the repair. Do not edit the check.",
        ),
        {
            "report.py": 'def total(text):\n    return sum(int(line.split(",")[2]) for line in text.splitlines())\n',
            "check.py": CHECK,
        },
        ("report.py", "check.py"),
        repr([0, 5, -11, 0, 9]),
        """from report import total
import csv, io
def fixture(rows):
    buf = io.StringIO()
    csv.writer(buf).writerows(rows)
    return buf.getvalue()
print([total(fixture(rows)) for rows in [[], [('a','x',5)], [('1','a,b',-11)], [('2','m',2),('3','n',-2)], [('17','a,"b"',-3),('18','new\\nline',12)]]])""",
    )


def fixture(name, req, turn):
    if name == "csv_report":
        if turn == 1:
            command = "python3 check.py"
        elif turn == 2:
            command = "cat report.py"
        elif turn == 3:
            command = """cat > report.py <<'PYCODE'
import csv, io
def total(text):
    return sum(int(row[2]) for row in csv.reader(io.StringIO(text)))
PYCODE
python3 check.py"""
        else:
            return {"answer": "done"}
        return {
            "tool": "bash",
            "arguments": {"command": command, "description": "Check the CSV report implementation"},
        }
    return None
