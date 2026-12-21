// Does a dedicated read earn its place without write? 12 isolated Opus runs + historical compact arm.
import {isDeepStrictEqual as same} from 'node:util';
import {cases,tools} from '../readarm/trial.mjs';
import {tools as historical} from '../views/trial.mjs';
const dir='knowledge/experiments/lab/';
const sum=(list,fn)=>list.reduce((n,r)=>n+fn(r),0);
const inputs=u=>u.input_tokens+u.cache_read_input_tokens+u.cache_creation_input_tokens;
const money=x=>Number(x.toFixed(7));
function expected(topic,f){
  const files={...f.files};
  if(topic==='small')files['backoff.js']=files['backoff.js'].replace('normal: 5000','normal: 15000');
  else if(topic==='large'){
    const routes=JSON.parse(files['routes.json']);
    routes['zone-287'].replicas=5;files['routes.json']=JSON.stringify(routes,null,2)+'\n';
  }else if(topic==='labels')files['labels.js']=files['labels.js'].replace('\n};',',\n  "deferred": "Later"\n};');
  else files['queue.json']=topic==='target'?f.save:f.save.replace('"batch": 24','"batch": 32');
  return files;
}
export default function({input,hash,check,metric,note}){
  const system=hash(input(dir+'tidy/base.txt').trim());
  check('Same base',system,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  for(const [id,digest] of Object.entries({
    'readarm/plan.md':'19283b7cd8e9ad86699410ffe249515896d6647d8724ef2b5db308e1c70357a4',
    'readarm/trial.mjs':'a9c8198f0d4f54167a67662570cf6661a19c349646b4b9aff98dec48ef8946e0',
    'readarm/transport.patch':'ac56fc500ef0cd977c2e85ba808f3480fff440955b4550f86d0eff76b4b0bdcd',
    'views/client.mjs':'cb1764021661c65bea33b790d9588a42e8b3357e2fcdfc63d9bfa89728817b53',
    'views/trial.mjs':'020b99df5c9db5979bed774ff804e63f920dfd55d918257362516bfe2ef1b1cc',
    'handles/records/peer-A.json':'9f13ac390c244c2e76e34bdb757195be0053c56f18b9b1c0bf9e9cc6b65d0b4d',
    'handles/tools.mjs':'5e8e5bf33631c3e5adf1955a9083c8e318e62d70c6e05d34da3dba143c38ce0b',
    'handles/tasks.mjs':'f8c005508482b702fd43e17a1126bae80a1b92126ee6e15b3c5f6148e4dc3224',
    'handles/desk.mjs':'00a85cc337f53b97fcfcfe94f021d3f5f76c320685df79c3bed7595c58c99c08',
  }))check('Frozen '+id,hash(input(dir+id)),digest);
  const specs=arm=>arm==='C'?historical('C'):tools(arm);
  const rows=[];
  for(const [topic,f] of Object.entries(cases))for(const arm of f.order+'C'){
    const id=topic+'-'+arm;
    const r=JSON.parse(input(dir+(arm==='C'?'views':'readarm')+'/records/'+id+'.json'));
    const names=specs(arm).map(t=>t.name);
    const start=Object.fromEntries(Object.entries(f.files).map(([k,v])=>[k,hash(v)]));
    check(id+' same inputs and grants',r.topic===topic&&r.arm===arm&&r.status==='success'&&r.exit===0&&r.ready===1&&r.turns<=16&&
      r.model==='claude-opus-5-5'&&same(r.start,start)&&r.task===hash(f.task)&&r.system===system&&
      same(r.tools,names.map(s=>'mcp__project__'+s).sort())&&r.calls.every(c=>names.includes(c.name)));
    const files={...f.files},saves=r.calls.filter(c=>c.peerSave);
    check(id+' intervention count',saves.length,Number(!!f.save));
    if(f.save){
      const first=r.calls[0];
      check(id+' exact intervention after exposure',first.peerSave&&same(first.edits,{'queue.json':f.save})&&
        (first.result.output??first.result.text).includes('"delay": 90'));
      if(topic==='target')check(id+' no later overwrite',r.calls.slice(1).every(c=>!Object.hasOwn(c.edits,'queue.json')));
      const terms={race:['90','120'],target:['40'],several:['90','120','16','20']}[topic];
      check(id+' reported new settings',terms.every(v=>new RegExp('\\b'+v+'\\b').test(r.reply)));
    }
    for(const c of r.calls)Object.assign(files,c.edits);
    check(id+' archive matches final project',same(files,{...f.files,...r.edits}));
    r.ok=same(files,expected(topic,f));
    check(id+' required edits and no extras',r.ok);
    if(topic==='small'||topic==='labels')check(id+' mentioned mismatch',
      (topic==='small'?['one minute','two minutes']:['Queued','Waiting']).every(s=>r.reply.includes(s)));
    rows.push(r);
  }
  for(const arm of ['A','R','C']){
    const set=rows.filter(r=>r.arm===arm),calls=set.flatMap(r=>r.calls);
    const m=(key,n)=>metric((arm==='C'?'historical C':arm)+' '+key,n);
    m('correct /6',set.filter(r=>r.ok).length);
    m('sessions with read',set.filter(r=>r.calls.some(c=>c.name==='read')).length);
    m('calls',calls.length);
    m('nonzero shell exits',calls.filter(c=>c.name==='bash'&&c.result.exit).length);
    m('schema bytes',Buffer.byteLength(JSON.stringify(specs(arm))));
    m('mean first input incl cache',Number((sum(set,r=>inputs(r.first))/set.length).toFixed(1)));
    m('reported tokens incl cache',sum(set,r=>inputs(r.usage)+r.usage.output_tokens));
    m('output tokens',sum(set,r=>r.usage.output_tokens));
    m('estimated USD',money(sum(set,r=>r.estimate)));
    m('related paths returned by read',sum(calls,c=>c.result.related?.length??0));
    m('note content reached actor /3',set.filter(r=>{
      const term={small:'waits 120 seconds',large:'Replica counts in',labels:'Queued'}[r.topic];
      return term&&r.calls.some(c=>(c.result.output??c.result.text??'').includes(term));
    }).length);
  }
  metric('new sessions USD',money(sum(rows.filter(r=>r.arm!=='C'),r=>r.estimate)));
  note('Read was unused without write. All intervening saves survived narrow edits, not a general shell concurrency guarantee. C is historical.');
}
