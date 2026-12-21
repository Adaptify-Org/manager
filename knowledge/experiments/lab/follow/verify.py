"""Offline queue probes, from any working directory inside the Manager repo."""
from pathlib import Path
import os, subprocess, sys, tempfile

revision = '9dbb6d9630aa6f8026ead16b586e625d03772260'
if sys.argv[1:] not in (['incident'], ['decisions']):
    raise SystemExit('choose incident or decisions')
probe = Path(__file__).with_name(sys.argv[1]+'.go.txt')
with tempfile.TemporaryDirectory() as d:
    root = Path(d)
    (root/'go.mod').write_text('module manager\n\ngo 1.26.0\n')
    (root/'main.go').write_bytes(probe.read_bytes())
    for sub in ('board/board.go','board/focus.go','board/needs.go','board/reservation.go',
                'privatejson/read.go','inbox/inbox.go','inbox/read.go'):
        f = root/'internal'/sub
        f.parent.mkdir(exist_ok=True,parents=True)
        f.write_bytes(subprocess.check_output(['git','--no-replace-objects','show',revision+':internal/'+sub],
                      env={**os.environ,'GIT_NO_LAZY_FETCH':'1'}))
    subprocess.run(['go','run','.'],cwd=d,env=dict(PATH=os.environ['PATH'],HOME=d,GOPROXY='off',
                   GOTOOLCHAIN='local',GOWORK='off',GOENV='off',CGO_ENABLED='0'),check=True,timeout=60)
