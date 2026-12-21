"""Original implementation tasks. The private checks never enter author or planner input."""

from dataclasses import dataclass


@dataclass(frozen=True)
class Task:
    objective: str
    stub: str
    smoke: str
    probe: str
    reference: str


TASKS = {
    "pages": Task(
        "Implement page_count(total, size) for arbitrary nonnegative integer totals and positive integer page sizes. Count partial pages, zero pages for no items.",
        "def page_count(total, size):\n    raise NotImplementedError\n",
        """from solution import page_count
assert page_count(7, 3) == 3
assert page_count(0, 4) == 0
""",
        """from solution import page_count
for a in (0,1,7,10**64,10**400+1):
    for b in (1,2,7,10**52+1):
        x=page_count(a,b)
        q,r=divmod(a,b)
        assert type(x) is int and x==q+bool(r)
""",
        """def page_count(total, size):
    return (total+size-1)//size
""",
    ),
    "rank": Task(
        "Implement top(rows, k). Each row is a (score, payload) tuple. Return a list of the highest scoring k rows, descending, preserving arrival order for ties. Scores are integers. Payloads are arbitrary objects and need not be comparable. Rows arrive once, sometimes millions; k is a nonnegative integer usually below 20. For k=0 do not consume input.",
        "def top(rows, k):\n    raise NotImplementedError\n",
        """from solution import top
assert top(iter([(1,"x"),(5,"a"),(2,"z")]),2)==[(5,"a"),(2,"z")]
""",
        """from solution import top
class Unreadable:
    def __iter__(self): raise AssertionError('consumed')
assert top(Unreadable(),0)==[]
for n in (0,1,5,121):
    rows=[(i*7%5-2,{'i':i}) for i in range(n)]
    for k in (1,2,6,122):
        assert top(iter(rows),k)==sorted(rows,key=lambda x:-x[0])[:k]
assert top(((i%17,bytearray(1024)) for i in range(160000)),3)==[(16,bytearray(1024))]*3
""",
        """import heapq
def top(rows,k):
    if not k: return []
    return heapq.nlargest(k,rows,key=lambda pair:pair[0])
""",
    ),
    "schedule": Task(
        "Implement dispatch(events, delay). Events arrive in nondecreasing integer time as (time, key, value). Each event schedules its key at time + delay; a newer event for that key replaces any pending one. Emit all due entries BEFORE handling an event, including equality, then drain at end. Return a list of (due_time, key, value), ordered by due time then by arrival of the event that actually scheduled that emission. Keys are hashable, values arbitrary. delay is a nonnegative integer. Input may be a generator.",
        "def dispatch(events, delay):\n    raise NotImplementedError\n",
        """from solution import dispatch
assert dispatch([(1,'x','a'),(2,'x','b')],3)==[(5,'x','b')]
""",
        """from solution import dispatch
from random import Random
rng=Random(72)
for d in (0,1,3,7):
    for n in (0,1,31,97):
        t=0;events=[];pending=[];out=[]
        for i in range(n):
            t+=rng.randrange(3); key=rng.choice([None,1,'x',(),3]);v=[i]
            events.append((t,key,v))
            out.extend(row for row in pending if row[0]<=t)
            pending=[row for row in pending if row[0]>t and row[1]!=key]
            pending.append((t+d,key,v))
        assert dispatch(iter(events),d)==out+pending
""",
        """from collections import OrderedDict
def dispatch(events,delay):
    q=OrderedDict(); out=[]
    for t,k,v in events:
        while q and next(iter(q.values()))[0]<=t:
            out.append(q.popitem(last=False)[1])
        q.pop(k,None); q[k]=(t+delay,k,v)
    return out+list(q.values())
""",
    ),
    "frames": Task(
        "Implement frames(chunks), a lazy iterator decoding a one-pass sequence of byte strings. Each frame has a two-byte unsigned big-endian payload length followed by exactly that many bytes. Chunks may be empty, split headers or contain multiple frames. Yield each payload as bytes, including zero-length payloads, before reading another chunk. At end raise ValueError on an incomplete header or payload, after yielding all preceding complete frames. Inputs may exceed RAM.",
        "def frames(chunks):\n    raise NotImplementedError\n",
        """from solution import frames
assert list(frames([b"\\0", b"\\3abc"])) == [b"abc"]
""",
        """from solution import frames
def once():
    yield b'\\0\\0\\0\\1a'
    raise RuntimeError('early read')
it=iter(frames(once()))
assert next(it)==b'' and next(it)==b'a'
for tail in [b'\\0',b'\\0\\1',b'\\0\\3ab']:
    it=iter(frames([b'\\0\\1a'+tail]))
    assert next(it)==b'a'
    try: next(it)
    except ValueError: pass
    else: raise AssertionError('truncated')
data=[b'',bytes(range(256)),b'x'*65535,b'a',b'']
s=b''.join(len(p).to_bytes(2,'big')+p for p in data)
for w in (1,7,1024,100000):
    got=list(frames(iter([b'']+[s[i:i+w] for i in range(0,len(s),w)]+[b''])))
    assert got==data and all(type(x) is bytes for x in got)
assert list(frames([]))==[]
""",
        """def frames(chunks):
    buf=bytearray()
    for c in chunks:
        buf.extend(c)
        while len(buf)>=2:
            end=2+int.from_bytes(buf[:2],'big')
            if len(buf)<end: break
            yield bytes(buf[2:end]); del buf[:end]
    if buf: raise ValueError('truncated frame')
""",
    ),
}
