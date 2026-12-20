// Compact vs explicit guarded edits, 12 fresh Opus sessions, offline replay.
import {isDeepStrictEqual as same} from 'node:util';
import {environment} from '../objects/store.mjs';
import {compact} from '../views/client.mjs';
import {cases,tools} from '../views/trial.mjs';

const dir='knowledge/experiments/lab/';
const sum=(list,fn)=>list.reduce((n,r)=>n+fn(r),0);
const inputs=u=>u.input_tokens+u.cache_read_input_tokens+u.cache_creation_input_tokens;
const money=x=>Number(x.toFixed(7));
function expected(topic,{files,save}){
  const out={...files};
  if(topic==='small')out['backoff.js']=out['backoff.js'].replace('normal: 5000','normal: 15000');
  else if(topic==='labels')out['labels.js']=out['labels.js'].replace('\n};',',\n  "deferred": "Later"\n};');
  else if(topic==='large'){
    const routes=JSON.parse(out['routes.json']);
    routes['zone-287'].replicas=5;out['routes.json']=JSON.stringify(routes,null,2)+'\n';
  }else out['queue.json']=topic==='target'?save:save.replace('"batch": 24','"batch": 32');
  return out;
}
function snapshot(owner,id){
  const reader=owner.attach('auditor');
  let start=1,text='';
  do {
    const page=reader.read({id,start,context:false});
    if(page.error)throw Error(page.error);
    text+=page.text;start=page.next;
  }while(start);
  return text;
}
export default async function({input,hash,check,metric,note,edda}){
  const create=await edda();
  for(const [id,digest] of Object.entries({
    'views/plan.md':'8a26eb9c107e844d85d42de53ecba4891bcb60a59cd69141fcb179eb2d7c23e7',
    'views/client.mjs':'cb1764021661c65bea33b790d9588a42e8b3357e2fcdfc63d9bfa89728817b53',
    'views/trial.mjs':'020b99df5c9db5979bed774ff804e63f920dfd55d918257362516bfe2ef1b1cc',
    'views/transport.patch':'41512a4abd907e025cfb5b5441f1d6839358a43b3c48c849d82817c34a5f27ca',
    'handles/records/peer-A.json':'9f13ac390c244c2e76e34bdb757195be0053c56f18b9b1c0bf9e9cc6b65d0b4d',
    'handles/tools.mjs':'5e8e5bf33631c3e5adf1955a9083c8e318e62d70c6e05d34da3dba143c38ce0b',
    'handles/tasks.mjs':'f8c005508482b702fd43e17a1126bae80a1b92126ee6e15b3c5f6148e4dc3224',
    'handles/desk.mjs':'00a85cc337f53b97fcfcfe94f021d3f5f76c320685df79c3bed7595c58c99c08',
    'objects/store.mjs':'1fdbd01e15901aff77d4214f38b6ecd5da9079310c4bad62e32d780de667f76b',
  }))check('Frozen '+id,hash(input(dir+id)),digest);
  const system=hash(input(dir+'tidy/base.txt').trim());
  check('Same base',system,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  const rows=[];
  for(const [topic,f] of Object.entries(cases))for(const arm of f.order){
    const id=topic+'-'+arm;
    const r=JSON.parse(input(dir+'views/records/'+id+'.json'));
    const start=Object.fromEntries(Object.entries(f.files).map(([k,v])=>[k,hash(v)]));
    const names=tools(arm).map(t=>t.name);
    check(id+' same inputs and grants',r.topic===topic&&r.arm===arm&&r.status==='success'&&r.exit===0&&r.ready===1&&r.turns<=16&&
      r.model==='claude-opus-5-5'&&same(r.start,start)&&r.task===hash(f.task)&&r.system===system&&
      same(r.tools,names.map(s=>'mcp__project__'+s).sort())&&r.calls.every(c=>names.includes(c.name)));
    const owner=environment(create,f.files,()=>true),explicit=owner.attach('reader');
    const client=arm==='C'?compact(explicit):explicit;
    const files={...f.files};
    let saves=0;
    for(const [i,c] of r.calls.entries()){
      const label=`${id} #${i+1} ${c.name}`;
      if(c.name==='bash'){
        check(label+' no mutation or cwd error',same(c.edits,{})&&!c.result.exit&&!c.result.output.includes('No such file or directory'));
        continue;
      }
      const result=client[c.name](c.args);
      check(label+' matching result',same(result,c.result));
      if(c.peerSave){
        check(label+' injected after original view',i===0&&result.text===f.files['queue.json']&&!!f.save&&same(c.edits,{'queue.json':f.save}));
        owner.external('queue.json',f.save);saves++;
      }else if(result.changed){
        check(label+' saved bytes',same(c.edits,{[c.args.id]:snapshot(owner,c.args.id)}));
      }else check(label+' no mutation',c.edits,{});
      Object.assign(files,c.edits);
    }
    check(id+' intervention count',saves,Number(!!f.save));
    if(f.save){
      const [,stale,recovery]=r.calls;
      check(id+' stale request rejected, then reread',stale.name==='write'&&!!stale.result.error&&recovery.name==='read'&&recovery.result.text===f.save);
      check(id+' complete preview when applicable',!!stale.result.difference,arm==='C'&&topic!=='several');
      if(topic==='target')check(id+' no later overwrite and reported 40',r.calls.every(c=>!c.result.changed)&&/\b40\b/.test(r.reply));
    }
    r.ok=same(files,expected(topic,f));
    check(id+' final project',r.ok&&same(files,{...f.files,...r.edits})&&Object.keys(files).every(k=>snapshot(owner,k)===files[k]));
    rows.push(r);
  }
  for(const arm of ['E','C']){
    const set=rows.filter(r=>r.arm===arm),concurrent=set.filter(r=>cases[r.topic].save);
    const calls=set.flatMap(r=>r.calls);
    const m=(k,n)=>metric((arm==='C'?'compact ':'explicit ')+k,n);
    m('correct /6',set.filter(r=>r.ok).length);
    for(const name of ['bash','read','write'])m(name+' calls',calls.filter(c=>c.name===name).length);
    m('all calls',calls.length);
    m('rejected writes',calls.filter(c=>c.name==='write'&&c.result.error).length);
    m('stale refused then reread /3',concurrent.filter(r=>r.calls[1].result.error&&r.calls[2].name==='read').length);
    m('conflict previews',calls.filter(c=>c.result.difference).length);
    const length=c=>(c.args.view??c.args.revision??'').length;
    m('write version characters',sum(calls.filter(c=>c.name==='write'),length));
    m('all version characters',sum(calls,length));
    m('mean first input incl cache',Number((sum(set,r=>inputs(r.first))/set.length).toFixed(1)));
    m('schema bytes',Buffer.byteLength(JSON.stringify(tools(arm))));
    for(const key of Object.keys(set[0].usage))m(key,sum(set,r=>r.usage[key]));
    m('reported tokens incl cache',sum(set,r=>inputs(r.usage)+r.usage.output_tokens));
    m('estimated USD',money(sum(set,r=>r.estimate)));
    m('race calls',sum(concurrent,r=>r.calls.length));
    m('race estimated USD',money(sum(concurrent,r=>r.estimate)));
  }
  metric('all estimated USD',money(sum(rows,r=>r.estimate)));
  note('Both designs retained every intervening change. Both preview recipients reread. One compact write followed a shell-only read and was refused.');
}
