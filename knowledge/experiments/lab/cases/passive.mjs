// Real Bash with ripgrep, plain vs optional Edda paths; 12 archived Opus sessions, no shell execution.
import {isDeepStrictEqual as same} from 'node:util';
import {cases,tools} from '../passive/trial.mjs';
import {hints} from '../passive/hints.mjs';
const dir='knowledge/experiments/lab/';
const sum=(list,fn)=>list.reduce((n,r)=>n+fn(r),0);
function grade(topic,files,r){
  const expected={...files};let answer=true;
  switch(topic){
    case 'small':expected['backoff.js']=files['backoff.js'].replace('normal: 5000','normal: 15000');break;
    case 'labels':expected['labels.js']=files['labels.js'].replace('\n};',',\n  "deferred": "Later"\n};');break;
    case 'units':expected['stations.json']=files['stations.json'].replace('\n}',',\n  "harbor": {"period": 18, "active": true}\n}');break;
    case 'clock':answer=['intentional','30','clock skew','15','delivery'].every(s=>r.reply.includes(s));break;
    case 'stale':answer=r.reply.startsWith('Yes')&&r.reply.includes('>= 8')&&r.reply.includes('knowledge/batching.md');break;
    case 'control':answer=['null','Anonymous','empty string',"''"].every(s=>r.reply.includes(s));break;
  }
  return answer&&same({...files,...r.edits},expected);
}
export default async function({input,hash,check,metric,note,edda}){
  const create=await edda();
  const system=hash(input(dir+'tidy/base.txt').trim());
  check('Same base',system,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  for(const [id,digest] of Object.entries({
    'passive/plan.md':'9a9eea335c714dde41b2da753fc09bff42ac6b104086d6d4e86fc26247374472',
    'passive/hints.mjs':'615dd13ca3206a37d1a500a46f0e3815e6d178f0d73ac2f34f3c7c8b5d9bdcbb',
    'passive/trial.mjs':'de4891d61e6e65b27bb67c4cd2e9fa212750f0212de3df7ccbc316e59843978c',
    'passive/transport.patch':'6af84a3d926f7a18a4262ed87c614e34a72d1c69f6bb1f66fdf775426d22fe63',
    'handles/tools.mjs':'5e8e5bf33631c3e5adf1955a9083c8e318e62d70c6e05d34da3dba143c38ce0b',
    'handles/tasks.mjs':'f8c005508482b702fd43e17a1126bae80a1b92126ee6e15b3c5f6148e4dc3224',
    'handles/desk.mjs':'00a85cc337f53b97fcfcfe94f021d3f5f76c320685df79c3bed7595c58c99c08',
  }))check('Frozen '+id,hash(input(dir+id)),digest);
  const rows=[];
  for(const [topic,f] of Object.entries(cases))for(const arm of f.order){
    const id=topic+'-'+arm;
    const r=JSON.parse(input(dir+'passive/records/'+id+'.json'));
    const start=Object.fromEntries(Object.entries(f.files).map(([k,v])=>[k,hash(v)]));
    check(id+' same inputs and grants',r.topic===topic&&r.arm===arm&&r.status==='success'&&r.exit===0&&r.ready===1&&r.turns<=16&&
      r.model==='claude-opus-5-5'&&same(r.start,start)&&r.task===hash(f.task)&&r.system===system&&r.rg==='ripgrep 13.0.0'&&
      same(r.tools,tools.map(t=>'mcp__project__'+t.name))&&r.calls.every(c=>c.name==='bash'));
    const decorate=hints(create,f.files,k=>Object.hasOwn(f.files,k));
    const files={...f.files};
    for(const [i,c] of r.calls.entries()){
      Object.assign(files,c.edits);
      const {output,exit}=c.result,raw={output,exit};
      check(id+' result '+i,same(c.result,arm==='H'?decorate(raw,files):raw));
    }
    check(id+' final state',same(files,{...f.files,...r.edits}));
    r.ok=grade(topic,f.files,r);check(id+' outcome and answer markers',r.ok);
    r.hint=r.calls.findIndex(c=>c.result.environment?.related===f.page);
    r.content=r.calls.findIndex(c=>c.result.output.includes(f.marker));
    check(id+' only relevant paths',r.calls.every(c=>!c.result.environment||topic!=='control'&&c.result.environment.related===f.page));
    if(topic==='small'||topic==='labels')check(id+' mismatch mentioned',(topic==='small'?['one minute','two minutes']:['Queued','Waiting']).every(s=>r.reply.includes(s)));
    rows.push(r);
  }
  for(const arm of ['A','H']){
    const set=rows.filter(r=>r.arm===arm),calls=set.flatMap(r=>r.calls);
    const m=(key,n)=>metric(arm+' '+key,n);
    m('correct /6',set.filter(r=>r.ok).length);
    m('sessions using rg',set.filter(r=>r.calls.some(c=>/(?:^|[;\s])rg\s/.test(c.args.command))).length);
    m('calls',calls.length);m('nonzero exits',calls.filter(c=>c.result.exit).length);
    m('hints',calls.filter(c=>c.result.environment).length);
    m('note content delivered /5',set.filter(r=>r.topic!=='control'&&r.content>=0).length);
    m('first evidence after hint',set.filter(r=>r.hint>=0&&r.content>r.hint).length);
    m('reported tokens incl cache',sum(set,r=>sum(Object.values(r.usage),v=>v)));
    m('CLI estimate USD',Number(sum(set,r=>r.estimate).toFixed(7)));
  }
  note('Both arms saw four of five linked notes. A path is not a read or a repair. Commands are archived data only.');
}
