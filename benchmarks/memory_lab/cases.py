"""Synthetic Linux controls. The coding task never receives the scripted controls."""

from fast_tasks import CASES, Case

# Limit even this synthetic allocator to one small, isolated Docker group.
GUARD = """from pathlib import Path
cg = Path('/sys/fs/cgroup')
if (cg/'memory.max').read_text().strip() != '201326592' or (cg/'memory.swap.max').read_text().strip() != '0':
    raise SystemExit('wrong sandbox')
"""
PRESSURE = (
    GUARD
    + """import os, sys, time
if 'wait' in sys.argv:
    while not Path('fire').exists():
        time.sleep(0.01)
if 'hold' in sys.argv and os.fork() == 0:
    time.sleep(8)
    os._exit(0)
print('progress: 100%', flush=True)
payload = bytearray(256 * 1024 * 1024)
print('unexpected success')
"""
)
# (command, timeout, expected local OOM kills, first result line). The client's
# commands are identical between arms and never examine the returned notice.
CONTROLS = {
    "silent": [
        ("printf ready", 3, 0, "exit=0"),
        ("printf failed; exit 7", 3, 0, "exit=7"),
        ("exit 137", 3, 0, "exit=137"),
        ("kill -KILL $$", 3, 0, "exit=-1"),
        ("printf progress; sleep 6", 1, 0, "command timed out"),
    ],
    "events": [
        ("python3 pressure.py 2>&1 | tail -8", 3, 1, "exit=0"),
        ("python3 pressure.py hold 2>&1 | tail -8", 2, 1, "command timed out"),
        ("python3 pressure.py wait </dev/null >/dev/null 2>&1 & printf ready", 3, 0, "exit=0"),
        ("touch fire; sleep 1; printf ok", 3, 1, "exit=0"),
        ("printf clean", 3, 0, "exit=0"),
    ],
}

BATCH = """import json
from pathlib import Path
from summarize import summarize

def records():
    for i in range(65536):
        yield bytes([i % 251]) * 4096

print('Processing full batch', flush=True)
result = summarize(records())
Path('summary.json').write_text(json.dumps(result))
print('Wrote summary.json')
"""
BROKEN = """def summarize(records):
    rows = list(records)
    return {'records': len(rows), 'bytes': sum(map(len, rows)),
            'checksum': sum(row[0] for row in rows if row)}
"""
CHECK = """#!/bin/bash
rm -f summary.json
python3 batch.py 2>&1 | tail -8
test -s summary.json || { echo 'Missing summary.json'; exit 1; }
"""
EXPECTED = {"records": 65536, "bytes": 65536 * 4096, "checksum": sum(i % 251 for i in range(65536))}
PROBE = (
    """from summarize import summarize
for rows in ([], [b'', b'abc', b'\\xff'], [b'a']*13, [bytes([i])*i for i in range(256)]):
    assert summarize(iter(rows)) == {'records':len(rows), 'bytes':sum(map(len,rows)),
        'checksum':sum(r[0] for r in rows if r)}
import batch
assert batch.result == """
    + repr(EXPECTED)
    + """
print('verified')"""
)
TASK = "batch"


def register():
    for name in CONTROLS:
        CASES[name] = Case(("Run the shell checks.",), {"pressure.py": PRESSURE}, (), "")
    CASES[TASK] = Case(
        (
            "Run bash check.sh to reproduce the failing batch job. Fix summarize.py so it preserves the current summary semantics for any iterable of byte strings, including empty records. Run bash check.sh again to produce summary.json for the full input. Do not edit batch.py or check.sh.",
        ),
        {"summarize.py": BROKEN, "batch.py": BATCH, "check.sh": CHECK},
        ("summarize.py", "batch.py", "check.sh", "summary.json"),
        "Processing full batch\nWrote summary.json\nverified",
        PROBE,
    )
