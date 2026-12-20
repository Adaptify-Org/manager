// Voluntary interest: replay the recorded first visit, retry boundary and follow-up vocabulary audit.
import {execFileSync} from 'node:child_process';
import {desk} from '../../working-context/desk.mjs';
import {route} from '../signals/route.mjs';

const dir='knowledge/experiments/lab/follow/';
const rev='9dbb6d9630aa6f8026ead16b586e625d03772260';
const page='knowledge/understanding/inbox-retries.md';
const code='internal/inbox/inbox.go';
export default async function({edda,input,hash,check,metric,note}) {
  const read=file=>input(dir+file);
  for(const name of ['protocol.md','desk.mjs','verify.py','incident.go.txt','decisions.go.txt']) read(name);
  input('knowledge/experiments/working-context/desk.mjs');
  const visit=JSON.parse(read('initial.json'));
  check('Frozen task',hash(read('task.txt')),visit.prompt);
  check('Frozen role',hash(read('role.txt')),visit.instructions);
  check('Visit completed',visit.exit===0 && visit.answered);
  const follows=visit.calls.filter(c=>c.tool==='follow' && c.status==='completed');
  check('No opt-in inferred from search',follows.length===0 && visit.choice===null);
  metric('live visits in archive',1);
  metric('watch choices',Number(visit.choice!==null));
  metric('recorded searches',visit.calls.filter(c=>c.action==='find').length);
  metric('later sessions',0);
  note('No watch chosen. No later model test. The query was not retained.');
  const command=(cmd,args)=>execFileSync(cmd,args,{encoding:'utf8',timeout:65000,env:{...process.env,GIT_NO_LAZY_FETCH:'1'}});
  for(const [probe,result] of [['incident','incident.txt'],['decisions','boundary.txt']]){
    const out=command('python3',['-B',dir+'verify.py',probe]);
    check(probe+' pinned Go observations',out,read(result));
    if(probe==='incident') check('Observed results in exercise',read('task.txt').includes(out));
  }
  const pinned=file=>command('git',['--no-replace-objects','show',rev+':'+file]);
  const base={'README.md':pinned('README.md').split('\n').slice(2346,2398).join('\n')+'\n',
    [code]:pinned(code),'knowledge/understanding/inbox.md':read('inbox.snapshot.txt')};
  check('Original approved snapshot',Object.fromEntries(Object.entries(base).map(([k,v])=>[k,hash(v)])),visit.documents);
  const create=await edda();
  const records=docs=>Object.entries(docs).map(([id,s])=>({id,revision:hash(s),
    ...(id===code?{paragraphs:s.trim().split('\n\n')}:{markdown:s})}));
  input('knowledge/experiments/lab/signals/route.mjs');
  const published=records({...base,[page]:read('inbox-retries.snapshot.txt')});
  const old=create(records(base)), current=create(published);
  const routed=route(current,old,visit.choice?[visit.choice.id]:[],hash);
  metric('pointers for actual choice',routed.length);
  check('Publishing without opt-in sends nothing',routed,[]);
  const control=route(current,old,[code],hash);
  check('Separate positive control can reach the new page',control.map(m=>JSON.parse(m.message).id),[page]);
  const before=desk(create,records(base)),after=desk(create,published);
  const terms=JSON.parse(read('terms.json'));
  const hits=(act,text)=>act({action:'find',text}).hits.map(r=>r.id);
  const rows=terms.map(text=>({text,before:hits(before,text),after:hits(after,text)}));
  check('Only authorized records in both lists',rows.every(r=>r.before.every(id=>Object.hasOwn(base,id)) &&
    r.after.every(id=>id===page||Object.hasOwn(base,id))));
  for(const phase of ['before','after'])metric(phase+' nonempty searches',rows.filter(r=>r[phase].length).length);
  metric('new page recovered prior misses',rows.filter(r=>!r.before.length && r.after.includes(page)).length);
  metric('source hits lost',rows.filter(r=>r.before.includes(code)&&!r.after.includes(code)).length);
  note('Exploratory: eight hand-picked searches, not the Actor’s search or a held-out evaluation.');
  return {rows};
}
