"""Compile only local pinned project code and hand-written probes. No model calls."""
from inputs import D,REV,get,read
import tempfile,subprocess as sp,os,sys
from pathlib import Path

def run(probe,rev=REV):
    with tempfile.TemporaryDirectory() as d:
        root=Path(d)
        (root/'go.mod').write_text('module manager\n\ngo 1.26.0\n')
        (root/'main.go').write_text(probe)
        for f in ('board/board.go','board/focus.go','board/needs.go','board/reservation.go','privatejson/read.go'):
            if rev!=REV and f not in ('board/board.go','privatejson/read.go'):continue
            p=root/'internal'/f
            p.parent.mkdir(exist_ok=True,parents=True)
            p.write_text(get('internal/'+f,rev))
        return sp.check_output(['go','run','.'],cwd=d,env=dict(PATH=os.environ['PATH'],HOME=d,GOPROXY='off',GOTOOLCHAIN='local',GOWORK='off',GOENV='off',CGO_ENABLED='0'),timeout=60,text=True)
if __name__=='__main__':print(run(read('probe.go.txt')),end='')

def drift():
    from inputs import OLD
    import json
    src=read('drift.go.txt')
    assert src.count('board.Input{}')==1
    return {'old':json.loads(run(src.replace('board.Input{}','nil'),OLD)),
            'current':json.loads(run(src))}
