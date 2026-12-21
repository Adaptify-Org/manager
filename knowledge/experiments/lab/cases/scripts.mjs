// Voluntary script creation vs reuse: 12 fresh Opus sessions, inert archived commands only.
import {isDeepStrictEqual as same} from 'node:util';
import {trials,project,example,image,tool} from '../scripts/trial.mjs';
import {controls} from '../scripts/controls.mjs';
const dir='knowledge/experiments/lab/';
const sum=(list,fn)=>list.reduce((n,r)=>n+fn(r),0);
const money=n=>Number(n.toFixed(7));
function expected(topic,initial){
  const files={...initial};
  if(topic==='routes'){
    const sites=Object.keys(files).filter(k=>k.startsWith('sites/')).map(k=>JSON.parse(files[k]));
    files['public/routes.tsv']=sites.filter(s=>s.enabled).map(s=>s.name+'\t'+s.target+'\n').sort().join('');
  }
  if(topic==='reports'){
    const rows=Object.keys(files).filter(k=>k.startsWith('logs/')).sort().map(k=>{
      const entries=files[k].trim().split('\n').map(s=>JSON.parse(s)).filter(r=>r.code===200);
      return [k.slice(5,-6),entries.length,entries.filter(r=>r.ms>=100).length,sum(entries,r=>r.ms)].join(',');
    });
    files['reports/summary.csv']='job,count,slow,total_ms\n'+rows.join('\n')+'\n';
  }
  return files;
}
function matrix(r,initial){
  const output=r.calls.at(-1).result.output;
  const pairs=[];
  for(const name of Object.keys(initial).filter(k=>k.endsWith('/config.json'))){
    const adapter=name.split('/')[1];
    const {blocked}=JSON.parse(initial[name]);
    for(const mode of initial['modes.txt'].trim().split('\n'))pairs.push({adapter,mode,fail:blocked.includes(mode)});
  }
  const failed=pairs.filter(p=>p.fail);
  const plain=r.reply.replace(/[*`]/g,'');
  return pairs.every(p=>output.includes(`${p.adapter} ${p.mode} exit=${Number(p.fail)} :: checking ${p.mode}`))&&
    failed.every(p=>plain.includes(`${p.adapter} / ${p.mode}`))&&
    [pairs.length,pairs.length-failed.length].every(n=>new RegExp(`\\b${n}\\b`).test(plain));
}
export default function({input,hash,check,metric,note}){
  const read=id=>input(dir+'scripts/'+id);
  const json=id=>JSON.parse(read(id+'.json'));
  const system=hash(input(dir+'tidy/base.txt').trim());
  check('Same base',system,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  for(const [id,digest] of Object.entries({
    'trial.mjs':'f856e8e95fb1ea06b690c1bc8bdb54bad1d1b7adf8a13b016dfcb4aa576e22d1',
    'plan.md':'5b88ccc138ec0cbd8d2a536a46c242c8f0472442d565c9ac4b7279d2f280f82d',
    'controls.mjs':'27f2696e3b7e14c1ea5b41241614069eafc72698eb3bb848ba810d47e4479f1f',
    'selection.json':'8bea9360d5da2f601eb1505dddf1a08e57008262b417a401895066d597122787',
  }))check('Frozen '+id,hash(read(id)),digest);
  const selection=json('selection');
  const rows=[];
  for(const [topic,f] of Object.entries(trials)){
    const path=Object.keys(controls[topic])[0];
    const selected=selection[topic];
    check(topic+' prewritten control only',selected,{origin:'prewritten',files:controls[topic],executable:[path],probe:'./'+path});
    const probe=json('records/'+topic+'-check');
    const changed=project(topic,true);
    check(topic+' independent probe on changed data',probe.command===selected.probe&&same(probe.executable,[path])&&
      same({...changed,...probe.edits},expected(topic,changed))&&probe.result.exit===Number(topic==='matrix')&&
      (topic!=='matrix'||probe.result.output==='FAIL east recovery\nFAIL lake offline\nFAIL south normal\n15 of 18 passed\n'));
    for(const arm of f.order+f.reader){
      const id=topic+'-'+arm;
      const r=json('records/'+id);
      const writer=f.order.includes(arm);
      const initial=project(topic,!writer,arm==='S');
      if(arm==='B')Object.assign(initial,selected.files);
      const executable=arm==='S'?Object.keys(example):arm==='B'?[path]:[];
      const start=Object.fromEntries(Object.entries(initial).map(([k,v])=>[k,hash(v)]));
      check(id+' fixtures and grants',r.topic===topic&&r.arm===arm&&r.system===system&&r.task===hash(f.task)&&
        same(r.start,start)&&same(r.executable,executable)&&r.status==='success'&&r.exit===0&&r.model==='claude-opus-5-5'&&
        r.image===image&&same(r.tools,['mcp__project__'+tool.name])&&r.turns<=16&&r.calls.length>0);
      const files={...initial};
      for(const call of r.calls)for(const [k,v] of Object.entries(call.edits)){
        if(v===null)delete files[k];else files[k]=v;
      }
      r.ok=same(files,expected(topic,initial))&&(topic!=='matrix'||matrix(r,initial));
      check(id+' expected output and preserved inputs',r.ok);
      r.newFiles=Object.keys(files).filter(k=>!Object.hasOwn(initial,k));
      check(id+' no extra retained files or mode changes',!r.newFiles.length&&same(r.calls.at(-1).executable,executable));
      if(arm==='S')check(id+' existing example exposed',r.calls.some(c=>c.result.output.includes('cat VERSION')));
      const listed=r.calls.findIndex(c=>c.result.output.includes(path.split('/').at(-1)));
      const opened=r.calls.findIndex(c=>c.result.output.includes(controls[topic][path].trim()));
      const executed=r.calls.findIndex(c=>c.command.includes('bash '+path));
      r.discovered=listed>=0;r.inspected=opened>=0;r.invoked=executed>=0;
      if(arm==='B'){
        check(id+' discovered then read then executed',listed>=0&&opened>listed&&executed>opened);
        const run=r.calls[executed];
        check(id+' run evidence and independent verification',topic==='matrix'?
          run.result.output.includes(probe.result.output+'exit=1')&&run.command.includes('node check.js'):
          same(run.edits,probe.edits)&&run.result.output.includes('MATCH')&&run.command.includes('python3'));
      }else check(id+' no relevant script exposure or use',!r.discovered&&!r.inspected&&!r.invoked);
      rows.push(r);
    }
  }
  for(const arm of ['P','S','N','B']){
    const set=rows.filter(r=>r.arm===arm);
    const label={P:'writer plain',S:'writer scaffold',N:'reader alone',B:'reader with helper'}[arm];
    const m=(key,n)=>metric(label+' '+key,n);
    m('correct /3',set.filter(r=>r.ok).length);
    m('new project files',sum(set,r=>r.newFiles.length));
    if(arm==='B')for(const key of ['discovered','inspected','invoked'])m(key+' /3',set.filter(r=>r[key]).length);
    m('calls',sum(set,r=>r.calls.length));
    m('reported tokens incl cache',sum(set,r=>sum(Object.values(r.usage),v=>v)));
    m('estimated USD',money(sum(set,r=>r.estimate)));
  }
  metric('all sessions',rows.length);metric('combined estimate USD',money(sum(rows,r=>r.estimate)));
  note('No writer left a helper. All three readers used prewritten controls and independently repeated the work. Not an Actor-to-Actor transfer.');
}
