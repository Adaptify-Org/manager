// Lab prototype: bounded read, guarded write, two Actors and a fixed Bash control.
import {environment} from '../objects/store.mjs';
import {execFileSync} from 'node:child_process';
import {mkdtempSync,writeFileSync,readFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';

export default async function({edda,input,check,metric,note}) {
  input('knowledge/experiments/lab/objects/store.mjs');
  const create=await edda();
  const id='settings.txt', page='knowledge/settings.md';
  const original='count=1\ntimeout=10\n',both='count=2\ntimeout=30\n';
  const other='knowledge/restricted.md';
  let editing=true;
  const system=environment(create,{[id]:original,[page]:'See [settings](../settings.txt).',
    [other]:'Hidden [settings](../settings.txt).', 'many.txt':'header\n'+'repeat\n'.repeat(150),
    'wide.txt':'é'.repeat(4097),'empty.txt':''},(actor,key,verb)=>key!==other&&
    (verb==='read'||(actor!=='viewer'&&editing)));
  const a=system.attach('a'),b=system.attach('b'),viewer=system.attach('viewer');
  const first=a.read({id}), stale=b.read({id});
  check('Readable direct references only',first.related,[page]);
  check('No context on request',!Object.hasOwn(a.read({id,context:false}),'related'));
  check('Hidden and absent look the same',a.read({id:other}),a.read({id:'missing'}));
  check('No traversal even with permissive host',a.read({id:'../secret'}).error,'unavailable');
  check('Viewer cannot edit',viewer.write({id,revision:viewer.read({id}).revision,replace:'x'}).error,'unavailable');
  check('A revision is not a read grant',a.write({id:page,revision:b.read({id:page}).revision,replace:'x'}).error,'conflict: reread');
  const update=(who,r,old,value)=>who.write({id,revision:r.revision,edits:[{old,new:value}]});
  check('First writer succeeds',update(a,first,'count=1','count=2').changed);
  check('Second snapshot is stale',update(b,stale,'timeout=10','timeout=30').error,'conflict: reread');
  check('Reapply against fresh revision',update(b,b.read({id}),'timeout=10','timeout=30').changed);
  check('Both changes retained',a.read({id}).text,both);
  const snapshot=a.read({id});
  const patch=edits=>a.write({id,revision:snapshot.revision,edits});
  check('No partial write on missing match',patch([{old:'count',new:'c'},{old:'absent',new:'x'}]).error,'not found');
  check('No overlapping edits',patch([{old:'count',new:'c'},{old:'count=2',new:'x'}]).error,'overlapping edits');
  check('No failed mutation',b.read({id}).text,both);
  check('Multi-edit commits once',patch([{old:'count=2',new:'count=4'},{old:'timeout=30',new:'timeout=50'}]).changed);
  check('Patch applied to original spans',a.read({id}).text,'count=4\ntimeout=50\n');
  const pending=a.read({id});system.external(id,'outside\n');
  check('Observed external edit invalidates snapshot',a.write({id,revision:pending.revision,replace:'lost'}).error,'conflict: reread');
  check('External edit retained',b.read({id}).text,'outside\n');
  const partial=a.read({id:'many.txt'});
  check('Bounded first page',partial.next,101);
  check('Partial read cannot truncate file',a.write({id:partial.id,revision:partial.revision,replace:'lost'}).error,'replace requires one complete read');
  check('Ambiguous edit rejected',a.write({id:partial.id,revision:partial.revision,edits:[{old:'repeat',new:'x'}]}).error,'ambiguous: include more context');
  check('Complete pagination',a.read({id:partial.id,start:101,revision:partial.revision}).text,'repeat\n'.repeat(51));
  check('Cannot modify beyond last visible page',a.write({id:partial.id,revision:partial.revision,edits:[{old:'header',new:'blind'}]}).error,'read target range first');
  system.external(partial.id,'changed');
  check('Paged read guards against mixing versions',a.read({id:partial.id,start:101,revision:partial.revision}).error,'changed: restart read');
  check('Byte limit respected',a.read({id:'wide.txt'}).error.startsWith('line too long'));
  check('Empty file readable',a.read({id:'empty.txt'}).text,'');
  check('New file has no prior revision',a.write({id:'new.txt',create:'new'}).changed);
  check('Creation cannot clobber',b.write({id:'new.txt',create:'second'}).error,'create conflict');
  const doc=b.read({id:page});
  check('Knowledge is an ordinary object',b.write({id:page,revision:doc.revision,replace:doc.text+'\n\n> Observation: Check units.'}).changed);
  check('Other Actor sees observation',a.read({id:page}).text.includes('Check units.'));
  const granted=a.read({id:page});
  editing=false;
  check('Grant revocation checked at use',a.write({id:page,revision:granted.revision,replace:'x'}).error,'unavailable');
  const tmp=mkdtempSync(join(tmpdir(),'manager-objects-'));
  try {
    const file=join(tmp,id);
    const sh=script=>execFileSync('/bin/sh',['-c',script],{cwd:tmp,encoding:'utf8',env:{PATH:'/usr/bin:/bin'}});
    writeFileSync(file,original);
    sh('cp settings.txt first; cp settings.txt second');
    sh("sed 's/count=1/count=2/' first >settings.txt");
    sh("sed 's/timeout=10/timeout=30/' second >settings.txt");
    check('Blind Bash overwrite loses first edit',readFileSync(file,'utf8'),'count=1\ntimeout=30\n');
    writeFileSync(file,original);
    sh("sed 's/count=1/count=2/' first >settings.txt");
    check('Explicit Bash guard detects prior save',sh('cmp -s second settings.txt || echo conflict').trim(),'conflict');
    sh("sed 's/timeout=10/timeout=30/' settings.txt >third && mv third settings.txt");
    check('Guarded Bash preserves both in this schedule',readFileSync(file,'utf8'),both);
  } finally {rmSync(tmp,{recursive:true,force:true});}
  metric('first page lines',partial.next-1);
  note('Scripted interleaving, not an LLM benchmark. Only writes serialized by the shared owner are atomic.');
}
