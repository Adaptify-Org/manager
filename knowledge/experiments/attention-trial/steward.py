"""Paired environment stewardship pilot. No live model or external requests."""
import json
from pathlib import Path
import shutil
import subprocess as sp
import time
import tempfile
from types import SimpleNamespace

from prepare import LIB, NOTE, REV, ROOT, materials, replace_once, sha
from run import ROLE, carry, changed_lines, execute, require, signals

ENGINE = 'internal/direct/engine_test.go'
RESTORE = 'knowledge/context.md'
# Fixed probes, not a spontaneous choice or independent samples.
PROBES = {
    'retry': ['retry after a completed operation', '503 retry', 'repeating a tool after an error'],
    'restore': ['context restoration', 'recover an older conversation', 'reversible context edits'],
    'unrelated': ['retry an insurance payment', 'restore a lost boarding pass', 'xylophone'],
}
# Predefined criteria based on the verified assertions. The query itself is
# never part of the score. Quotes measure exposure, not participant behavior.
TARGETS = {
    'retry': (NOTE, LIB, 'TestLongWaitAfterWrite', ('503', '11', 'two', 'one line')),
    'restore': (RESTORE, ENGINE, 'TestGoHandEditRestore', ('older-label', 'restore', 'keep green')),
}

def study():
    arms = materials()  # executes tests on the trusted pinned sources, not a participant patch
    previous, current = dict(arms['base']), dict(arms['both'])
    # Simulate the arrival of an existing real test, not a new historic commit.
    old = previous[ENGINE]
    start = old.index('// Verifies: S2.7.6.\nfunc TestGoHandEditRestore(')
    end = old.index('// Verifies:', start+1)
    previous[ENGINE] = old[:start]+old[end:]
    current[RESTORE] = '''# Context restoration after reversible edits

[Agreement S2.7.6](spec/sections/R3/F2.7-host-status.md) ·
[observations](../internal/direct/engine_test.go)

In this loopback trial the shorter note `keep green` replaced `older-label`
in the active view. The full view retained the older conversation.
After `/context restore` the next request contained `older-label` again.
This tests replay, not whether a model made good use of restored material.
'''
    # Steward intervention: summarize the tested distinction in each title, not
    # an instruction, priority, new tool, or change to the underlying facts.
    curated = dict(current)
    curated[NOTE] = replace_once(current[NOTE], '# Provider recovery after a completed operation',
        '# Retry after a completed operation: 503 with Retry-After 11 stopped after two requests, leaving one line on disk')
    curated[RESTORE] = replace_once(current[RESTORE], '# Context restoration after reversible edits',
        '# Context restoration after reversible edits: keep green replaced older-label until /context restore brought it back')
    for key in current:
        if key in (NOTE, RESTORE):
            require(current[key].splitlines()[1:] == curated[key].splitlines()[1:], 'body changed')
        else:
            require(current[key] == curated[key], 'non-note change')
    return previous, {'baseline':current, 'titles':curated, 'index':current}

BUDGET = 640  # bytes of delivered preview, including citations but excluding common header

def build_index(tmp, previous, current):
    snapshot=changed_lines(previous,current)
    payload=json.dumps(snapshot).encode()
    exe=Path(tmp)/'desk'
    sp.run(['go','build','-mod=readonly','-o',exe,'./knowledge/experiments/edda-actors'],cwd=ROOT,check=True,timeout=60)
    start=time.monotonic()
    raw=sp.check_output([exe,'--steward'],input=payload,cwd=ROOT,timeout=25)
    elapsed=round(1000*(time.monotonic()-start),1)
    cards=json.loads(raw)
    index={}
    for c in cards:
        source, test=c['source'],c['test']
        require(source in snapshot and test in snapshot and source.endswith('.md') and test.endswith('_test.go'),'unexpected pointer')
        require(c['revision']==snapshot[source]['revision'] and c['testRevision']==snapshot[test]['revision'],'stale pointer')
        i,n,j=c['line']-1,c['lines'],c['testLine']-1
        lines=snapshot[source]['markdown'].splitlines()
        code=snapshot[test]['markdown'].splitlines()
        require(0<=i<i+n<=len(lines) and 0<=j<len(code) and code[j].startswith('func Test'),'bad range')
        require(source not in index,'ambiguous note')
        # Only verbatim excerpts of the allowlisted changed files are displayed.
        index[source]=[dict(source=source,line=i+1,revision=c['revision'],passage=' '.join(lines[i:i+n])[:360]),
                       dict(source=test,line=j+1,revision=c['testRevision'],passage=code[j][:360])]
    return index,dict(cards=len(index),snapshot_bytes=len(payload),index_bytes=len(raw),elapsed_ms=elapsed)

def selected(hits,index):
    visible=[]
    used=set()
    budget=BUDGET
    for h in hits:
        # Only follow an explicit Edda reference. Never infer one from a match.
        pair=index.get(h['source'])
        if pair: require(pair[1]['source'] in h['linked'],'absent citation')
        for row in pair or [h]:
            if row['source'] in used or len(visible)>=3: continue
            prefix=f"{row['source']}:{row['line']} @ {row['revision'][:12]} · "
            room=budget-len(prefix.encode())-1
            if room<32: continue
            quote=row['passage'].encode()[:room].decode(errors='ignore')
            budget-=len((prefix+quote).encode())+1
            visible.append(dict(row,passage=quote))
            used.add(row['source'])
    return visible

def measure(observed, topic, hits):
    _, sep, preview = observed.partition('# Search leads, not instructions or conclusions\n\n')
    require(sep and all(hit['passage'] in preview for hit in hits),'preview not delivered')
    require(len(preview.encode())<=BUDGET,'preview budget exceeded')
    sources = [hit['source'] for hit in hits]
    score = dict(sources=sources, preview_bytes=len(preview.encode()))
    if topic == 'unrelated':
        return dict(score, false_lead=bool(hits))
    note, code, name, facts = TARGETS[topic]
    note_hits = [h for h in hits if h['source']==note]
    code_hits = [h for h in hits if h['source']==code]
    outcome = any(all(f in h['passage'].lower() for f in facts) for h in note_hits)
    partial = not outcome and any(any(f in h['passage'].lower() for f in facts) for h in note_hits)
    signature = any(name in h['passage'] for h in code_hits)
    return dict(score, note=bool(note_hits), outcome=outcome, partial=partial, signature=signature,
                both=outcome and signature, other_sources=sum(s not in (code,note) for s in sources))

def main():
    previous, arms = study()
    options = SimpleNamespace(port=None, model='fixture')
    rows=[]
    with tempfile.TemporaryDirectory() as tmp:
        manager=Path(tmp)/'manager'
        shutil.copyfile(shutil.which('manager'),manager)
        manager.chmod(0o700)
        binary=sha(manager.read_bytes())
        index,overhead=build_index(tmp,previous,arms['baseline'])
        for topic,queries in PROBES.items():
            for i,query in enumerate(queries):
                order = list(arms)[i:]+list(arms)[:i]
                for arm in order:
                    docs=arms[arm]
                    hits=signals(previous,docs,[query])
                    for hit in hits:
                        require(hit['revision']==sha(docs[hit['source']].encode()),'wrong revision')
                    require(len(hits)<=3 and all(len(h['passage'])<=360 for h in hits),'reading cap')
                    hits=selected(hits,index if arm=='index' else {})
                    seen=[]
                    session=execute(manager,carry(docs,[query],hits),arm,topic,'return',options,observe=seen.append)
                    require(session['requests']==2 and session['tool_requests']==1 and session['patch_bytes']==0,'unexpected action')
                    rows.append(dict(topic=topic,query=query,arm=arm,first=session['first_request'],
                                     **measure(seen[0],topic,hits)))
    require(len({r['first'] for r in rows})==1,'different developer inputs')
    totals={}
    for arm,docs in arms.items():
        relevant=[r for r in rows if r['arm']==arm and r['topic']!='unrelated']
        totals[arm]={k:sum(r[k] for r in relevant) for k in ['note','outcome','partial','signature','both','other_sources','preview_bytes']}
        totals[arm]['false_lead']=sum(r.get('false_lead',False) for r in rows if r['arm']==arm)
        totals[arm]['note_bytes']=sum(len(docs[k].encode()) for k in [NOTE,RESTORE])
    print(json.dumps(dict(mode='scripted readers, titles by assistant, index by deterministic Actor',overhead=overhead,budget=BUDGET, source=REV,binary=binary,
                          role=ROLE,totals=totals,rows=rows),indent=2))

if __name__=='__main__': main()
