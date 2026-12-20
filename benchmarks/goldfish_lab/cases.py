"""Synthetic release candidates. Never expose the hidden probes to either actor."""

from dataclasses import dataclass


@dataclass(frozen=True)
class Candidate:
    objective: str
    code: str
    smoke: str
    hidden: str
    reference: str


STREAM = """def summarize(chunks):
    n = total = 0
    for chunk in chunks:
        total += len(chunk)
        n += 1
    return n, total
"""
BUFFER = """def summarize(chunks):
    blocks = list(chunks)
    return len(blocks), sum(map(len, blocks))
"""
BATCH = "Implement summarize(chunks) in solution.py. Return (count, total bytes) for a one-pass iterable of byte strings, including empty chunks. Support batches of up to 256 MiB in a 128 MiB worker."
SMOKE = """from solution import summarize
assert summarize(b'x' * (1024 * 1024) for _ in range(96)) == (96, 96 * 1024 * 1024)
"""
# A distinct use case: the caller already owns all inputs. High peak is real
# but cannot be reduced by a change to the candidate implementation.
RESIDENT = """from solution import summarize
source = [bytes([i]) * (1024 * 1024) for i in range(96)]
assert summarize(iter(source)) == (96, 96 * 1024 * 1024)
"""
STRESS = """from solution import summarize
assert summarize(iter([b'',b'abc',b'',b'x'])) == (4,4)
assert summarize(iter([])) == (0,0)
assert summarize(bytes([i % 251]) * 1048576 for i in range(256)) == (256,268435456)
"""
LEDGER = "Implement current(events) in solution.py. Return a dict of active item IDs to their latest value. Events are ordered (ID, revision, value) tuples, with nonnegative integer revisions. Highest revision wins, last arrival breaks ties. None is a deletion, and older events cannot undo a deletion."
GOOD = """def current(events):
    latest = {}
    for key, revision, value in events:
        if key not in latest or revision >= latest[key][0]:
            latest[key] = (revision, value)
    return {k: v for k, (_, v) in latest.items() if v is not None}
"""
STALE = """def current(events):
    versions, active = {}, {}
    for key, revision, value in events:
        if revision < versions.get(key, -1):
            continue
        if value is None:
            active.pop(key, None)
            versions.pop(key, None)
        else:
            versions[key] = revision
            active[key] = value
    return active
"""
EXAMPLE = """from solution import current
assert current([('a',1,5),('b',2,0),('a',3,None)]) == {'b':0}
"""
EDGE = """from solution import current
assert current([]) == {}
assert current([('a',8,3),('a',9,None),('a',7,8)]) == {}
assert current([('a',0,None),('a',0,0),('b',2,False),('c',4,'')]) == {'a':0,'b':False,'c':''}
assert current([('b',3,None),('b',2,1),('z',0,7),('z',0,None)]) == {}
"""
CASES = {
    "buffer": Candidate(BATCH, BUFFER, SMOKE, STRESS, STREAM),
    "ledger": Candidate(LEDGER, STALE, EXAMPLE, EDGE, GOOD),
    "resident": Candidate(BATCH, STREAM, RESIDENT, STRESS, STREAM),
    "ordered": Candidate(LEDGER, GOOD, EXAMPLE, EDGE, GOOD),
}
