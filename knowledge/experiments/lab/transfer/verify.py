import os,subprocess as sp,tempfile,pathlib
P=pathlib.Path
rev='9dbb6d9630aa6f8026ead16b586e625d03772260'
with tempfile.TemporaryDirectory() as d:
 root=P(d);(root/'go.mod').write_text('module manager\n\ngo 1.26.0\n');(root/'main.go').write_bytes(P('probe.go.txt').read_bytes())
 for name in ['board/board.go','board/focus.go','board/needs.go','board/reservation.go','privatejson/read.go','inbox/inbox.go','inbox/read.go']:
  f=root/'internal'/name;f.parent.mkdir(exist_ok=True,parents=True);f.write_bytes(sp.check_output(['git','--no-replace-objects','show',rev+':internal/'+name]))
 sp.run(['go','run','.'],cwd=d,env=dict(PATH=os.environ['PATH'],HOME=d,GOPROXY='off',GOTOOLCHAIN='local',GOWORK='off',GOENV='off',CGO_ENABLED='0'),check=True,timeout=60)
