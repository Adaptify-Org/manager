"""Reconstruct all session inputs, not model calls. Output only to the local lab."""
import json
from inputs import (read,code,task,full,audit,docs,optional_prompt,selected_prompt,
                    fresh,sha,selected)
from verify import run,drift


def expected():
    roles=['once','ongoing']
    base=docs(False)
    initial={k:v for k,v in base.items() if not k.endswith('reservation.go')}
    sessions={}
    def add(label,prompt,files=None,artifact=None):
        system=read('system.txt')+(read(label+'.txt') if label in roles else '')
        entry={'system':sha(system),'prompt':sha(prompt)}
        if files:entry['documents']={k:sha(v) for k,v in files.items()}
        if artifact:entry['artifact']=sha(read(artifact))
        sessions[label]=entry
    for label in roles:add(label,read('incident.txt'),initial)
    for t in ('replay','needs'):
        add('writer-'+t,read('writer.txt')+'\n'+code(t),artifact=t+'.draft.txt')
        for arm in ('manual','source','draft','excerpt'):
            add(t+'-'+arm,task(t,arm))
        add(t+'-selected',selected_prompt(t))
    add('review',audit(),artifact='errata.draft.txt')
    add('fresh-review',fresh(True))
    add('fresh-draft',fresh(False))
    for label in ('bare','passive','pointer'):
        add(label,optional_prompt(label),docs(label!='bare'))
    return sessions


if __name__=='__main__':
    print(json.dumps(dict(expected=expected(),docs=docs(True),full=full('replay'),
        selected={t:len(selected(t).encode()) for t in ('replay','needs')},
        key=json.loads(run(read('probe.go.txt'))),fresh=json.loads(run(read('fresh.go.txt'))),
        drift=drift())))
