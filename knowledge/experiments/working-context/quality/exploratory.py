"""Post-hoc robustness probes, deliberately excluded from the frozen scores."""
from pathlib import Path
import sys
import tempfile
from dataclasses import replace
from run import HERE, TASKS, init, score

root = Path(sys.argv[1]).resolve() if len(sys.argv)>1 else HERE/'record'
extra = replace(TASKS['overlay'],private=(
    'overlay({nil=>1},{nil=>nil})=={}',
    'overlay({false=>{a:1}},{false=>{b:2}})=={false=>{a:1,b:2}}',
))
for arm in ('M','F'):
    with tempfile.TemporaryDirectory() as d:
        repo=Path(d)/'fixture'
        init(repo,extra)
        print(arm, score(extra,repo,root/('overlay-'+arm+'.patch'))['hidden'])
