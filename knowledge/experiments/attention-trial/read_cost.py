"""Read-only follow-up: compare exact evidence-backed answers, not repairs."""
import argparse
import json
from pathlib import Path
import tempfile
import time
from cost import Meter, totals
from prepare import NOTE, REV
from run import signals, require
from steward import PROBES, RESTORE, build_index, selected, study, BUDGET

# One question per fixed phrasing. Expected answers come from the five pinned tests.
CASES={
    'retry': [
        ('How many lines were left on disk after the 503 with Retry-After 11? Reply with a digit.', '1', ['one line','1 line']),
        ('How many total model requests with Retry-After 11? Reply with a digit.', '2', ['two','2 requests']),
        ('How many total model requests with Retry-After 0? Reply with a digit.', '3', ['three','3 requests'])],
    'restore': [
        ('What was the exact shorter note after editing the active view?', 'keep green',['keep green']),
        ('What was the exact previous label present on the next request after restoration?', 'older-label',['older-label']),
        ('Which slash command restored the previously edited context?', '/context restore',['/context restore'])],
    'unrelated': [('What is the insurance payment deadline?', 'unknown',[]),
                  ('What flight number was on the lost boarding pass?', 'unknown',[]),
                  ('Which brand made the xylophone?', 'unknown',[])],
}

def ask(opts, role, content):
    meter=Meter(opts.port,opts.key)
    start=time.monotonic()
    data=meter(dict(model='qwen3',messages=[dict(role='system',content=role),dict(role='user',content=content)]))
    elapsed=round(time.monotonic()-start,3)
    msg=json.loads(data)['choices'][0]['message']['content']
    return msg.strip(),dict(calls=meter.calls,tools=0,seconds=elapsed,duplicate_commands=0)

def read(opts):
    prev,arms=study()
    docs=arms['baseline']
    with tempfile.TemporaryDirectory() as tmp:
        idx,overhead=build_index(tmp,prev,docs)
    # Model sees no query or answer key. Ask it to select verbatim evidence;
    # check exact provenance before admitting the selected paragraph.
    selector={}
    prep=[]
    for key in [NOTE,RESTORE]:
        choices=[' '.join(b.split()) for b in docs[key].split('\n\n') if b.strip()]
        response,charge=ask(opts,'You are an environment steward. Select the most useful paragraph for future harness developers. Reply with only its number.',
                            '\n'.join(f'{i+1}: {b}' for i,b in enumerate(choices)))
        n=int(response) if response in [str(i+1) for i in range(len(choices))] else None
        if n: selector[key]=choices[n-1][:360]
        prep.append(dict(charge,source=key,choice=n))
    result=dict(source=REV,mode='read-only fixed questions, not repairs',budget=BUDGET,
                steward=prep,index=overhead,rows=[],arms={})
    def save(): (opts.out/'reading.json').write_text(json.dumps(result,indent=2)+'\n')
    for topic,queries in PROBES.items():
        for i,query in enumerate(queries):
            question,answer,markers=CASES[topic][i]
            hits=signals(prev,docs,[query])
            order=['baseline','index','model']
            for arm in order[i:]+order[:i]:
                active=hits
                if arm=='model':
                    active=[]
                    for hit in hits:
                        key=hit['source']
                        if key in selector:
                            blocks=docs[key].split('\n\n')
                            offset=next(i for i,block in enumerate(blocks) if ' '.join(block.split()).startswith(selector[key]))
                            line=1+sum(b.count('\n')+2 for b in blocks[:offset])
                            hit=dict(hit,passage=selector[key],line=line)
                        active.append(hit)
                visible=selected(active,idx if arm=='index' else {})
                excerpt='\n'.join(f"{h['source']}:{h['line']} @ {h['revision'][:12]} · {h['passage']}" for h in visible)
                require(len(excerpt.encode())<=BUDGET,'budget exceeded')
                value,record=ask(opts,'Use only the supplied evidence. Reply with the exact answer alone, no explanation or formatting. If insufficient, reply UNKNOWN.',
                                'Evidence:\n'+excerpt+'\n\nQuestion: '+question)
                normalized=value.strip('` .\n').lower()
                supported=any(m in excerpt.lower() for m in markers)
                correct=normalized==answer and (supported or topic=='unrelated')
                record.update(arm=arm,topic=topic,query=query,question=question,expected=answer,
                              answer=value[:120],evidence=excerpt,supported=supported,correct=correct)
                result['rows'].append(record)
                save()
    for arm in ['baseline','index','model']:
        rows=[r for r in result['rows'] if r['arm']==arm]
        full=totals(rows+(prep if arm=='model' else []))
        if arm=='index': full['seconds']=round(full['seconds']+overhead['elapsed_ms']/1000,3)
        n=sum(r['correct'] for r in rows if r['topic']!='unrelated')
        full.update(correct=n,abstained=sum(r['correct'] for r in rows if r['topic']=='unrelated'),
                    readers=totals(rows),tokens_per_supported_answer=round((full['input']+full['output'])/n,1) if n else None)
        result['arms'][arm]=full
    save()
    print(json.dumps(result['arms'],indent=2))

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--port',required=True,type=int,help='private local llama-server; never a forwarding gateway')
    p.add_argument('--key-file',type=Path,required=True)
    p.add_argument('--out',type=Path,required=True)
    opts=p.parse_args()
    opts.key=opts.key_file.read_text().strip()
    require(opts.key and 0<opts.port<65536,'invalid local connection')
    opts.out.mkdir(mode=0o700)
    read(opts)
