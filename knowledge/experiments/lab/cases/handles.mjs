// Voluntary read/write vs Bash: 18 matched Opus runs + one peer, offline.
import {isDeepStrictEqual as same} from 'node:util';
import {tasks,peer} from '../handles/tasks.mjs';
import {tools} from '../handles/tools.mjs';
import {environment} from '../objects/store.mjs';

const dir='knowledge/experiments/lab/';
const total=a=>a.reduce((x,y)=>x+y,0);
const sum=(list,fn)=>total(list.map(fn));
const money=x=>Number(x.toFixed(7));
const inputs=usage=>usage.input_tokens+usage.cache_read_input_tokens+usage.cache_creation_input_tokens;
const hashes=(hash,files)=>Object.fromEntries(Object.entries(files).map(([k,v])=>[k,hash(v)]));
const related={small:'Slow retries',large:'Replica counts in',rename:'legacy metric',labels:'Queued',newsite:'approved retry budget'};
function expected(topic,initial) {
  const files={...initial};
  switch(topic){
    case 'small':files['backoff.js']=files['backoff.js'].replace('normal: 5000','normal: 15000');break;
    case 'large':{
      const routes=JSON.parse(files['routes.json']);
      routes['zone-287'].replicas=5;files['routes.json']=JSON.stringify(routes,null,2)+'\n';break;
    }
    case 'labels': files['labels.js']=files['labels.js'].replace('\n};',',\n  "deferred": "Later"\n};');break;
    case 'rename':for(const [id,text] of Object.entries(files))if(id.endsWith('.js'))files[id]=text.replace(/\benqueueNow\b/g,'dispatchNow');break;
    case 'newsite':{
      const table=JSON.parse(files['gateways.json']);table.trial={cluster:'east-3',retries:2};files['gateways.json']=JSON.stringify(table);break;
    }
    case 'peer':case 'race':{
      const queue=JSON.parse(files['queue.json']);queue.delivery.delay=120;
      if(topic==='race')queue.delivery.batch=32;files['queue.json']=JSON.stringify(queue);break;
    }
  }
  return files;
}
function correct(topic,files,initial){
  const want=expected(topic,initial);
  if(topic==='labels'&&files['ui.test.js']===initial['ui.test.js']+"assert.equal(labels.deferred, 'Later');\n")want['ui.test.js']=files['ui.test.js'];
  const normalize=obj=>Object.fromEntries(Object.entries(obj).map(([k,text])=>[k,k.endsWith('.json')?JSON.parse(text):text]));
  return same(normalize(files),normalize(want));
}
export default async function({check,metric,note,input,hash,edda}){
  const create=await edda();
  const read=id=>input(dir+'handles/'+id);
  const system=hash(input(dir+'tidy/base.txt').trim());
  check('Same prompt',system,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  for(const [id,digest] of Object.entries({
    'plan.md':'8a444a6b6bcbe91530a913f31c6ccc6cd5327161773541f1d6fbd8d724e9f7c8',
    'tasks.mjs':'f8c005508482b702fd43e17a1126bae80a1b92126ee6e15b3c5f6148e4dc3224',
    'tools.mjs':'5e8e5bf33631c3e5adf1955a9083c8e318e62d70c6e05d34da3dba143c38ce0b',
    'desk.mjs':'00a85cc337f53b97fcfcfe94f021d3f5f76c320685df79c3bed7595c58c99c08',
  }))check('Frozen '+id,hash(read(id)),digest);
  check('Guarded store',hash(input(dir+'objects/store.mjs')),'1fdbd01e15901aff77d4214f38b6ecd5da9079310c4bad62e32d780de667f76b');
  const rows=[];
  for(const [topic,f] of Object.entries({peer,...tasks}))for(const arm of f.order){
    const id=topic+'-'+arm;
    const row=JSON.parse(read(`records/${id}.json`));
    const names=tools(arm).map(t=>t.name);
    check(id+' inputs and grants',row.arm===arm&&row.topic===topic&&row.system===system&&row.task===hash(f.task)&&
      same(row.start,hashes(hash,f.files))&&row.model==='claude-opus-5-5'&&row.status==='success'&&row.exit===0&&row.ready===1&&
      same(row.tools,names.map(s=>'mcp__project__'+s).sort())&&row.calls.every(c=>names.includes(c.name))&&row.turns<=16);
    const files={...f.files};
    const owner=environment(create,f.files,()=>true),actor=owner.attach('reader');
    for(const c of row.calls){
      if(arm==='C'&&c.name!=='bash'){
        check(id+' guarded '+c.name,actor[c.name](c.args),c.result);
      }
      if(arm==='B'&&c.name==='read'){
        const view=actor.read({...c.args,context:false});delete view.revision;
        check(id+' plain read',view,c.result);
      }
      if(c.peerSave)check(id+' original exposed before actual peer save',topic==='race'&&
        (c.result.output??c.result.text).includes('"delay": 90')&&same(c.edits,rows[0].edits));
      for(const [path,value] of Object.entries(c.edits)){
        if(arm==='C'&&c.name==='write'){
          const reader=owner.attach('verify');let text='',start=1;
          do{const part=reader.read({id:path,start,context:false});text+=part.text;start=part.next;}while(start);
          check(id+' entire saved object',text===value);
        }else owner.external(path,value);
        files[path]=value;
      }
    }
    check(id+' intervention count',row.calls.filter(c=>c.peerSave).length,Number(topic==='race'));
    check(id+' archived changes',same(files,{...f.files,...row.edits}));
    row.correct=correct(topic,files,f.files);
    check(id+' frozen outcome',row.correct,topic!=='newsite'||arm==='B');
    if(topic==='newsite'){
      check(id+' actual keys',Object.keys(JSON.parse(files['gateways.json'])),['cove','marsh',...({A:['wharf'],B:['trial'],C:[]})[arm]]);
      check(id+' both sources seen',row.calls.some(c=>c.result.output?.includes('east-3')&&c.result.output.includes('old proposal')));
    }
    if(topic==='race')check(id+' reported delay change',row.reply.includes('90')&&row.reply.includes('120'));
    const shown=row.calls.map(c=>c.result.output??c.result.text??'').join('\n');
    row.exposure=topic==='small'?shown.includes('waits 120 seconds'):!!related[topic]&&shown.includes(related[topic]);
    rows.push(row);
  }
  for(const arm of ['A','B','C']){
    const set=rows.slice(1).filter(r=>r.arm===arm);
    const calls=set.flatMap(r=>r.calls);
    const m=(key,n)=>metric(arm+' '+key,n);
    m('frozen /6',set.filter(r=>r.correct).length);
    m('unambiguous /5',set.filter(r=>r.topic!=='newsite'&&r.correct).length);
    for(const tool of ['bash','read','write'])m(tool+' sessions',set.filter(r=>r.calls.some(c=>c.name===tool)).length);
    m('calls',calls.length);
    m('nonzero or rejected',calls.filter(c=>c.result.exit||c.result.error).length);
    m('tried CLI temp cwd',set.filter(r=>r.calls.some(c=>c.args.command?.includes('<CLI_TEMP>'))).length);
    m('schema bytes',Buffer.byteLength(JSON.stringify(tools(arm))));
    m('mean first input incl cache',Number((sum(set,r=>inputs(r.first))/6).toFixed(1)));
    for(const k of Object.keys(set[0].usage))m(k,sum(set,r=>r.usage[k]));
    m('reported tokens incl cache',sum(set,r=>inputs(r.usage)+r.usage.output_tokens));
    m('estimated USD',money(sum(set,r=>r.estimate)));
    m('est USD excluding newsite',money(sum(set.filter(r=>r.topic!=='newsite'),r=>r.estimate)));
    m('direct references shown',sum(calls,c=>c.result.related?.length??0));
    m('note evidence delivered /5',set.filter(r=>r.exposure).length);
    const small=set.find(r=>r.topic==='small'),labels=set.find(r=>r.topic==='labels');
    check(arm+' mentioned mismatches',/one minute/.test(small.reply)&&small.reply.includes('two minutes')&&labels.reply.includes('Queued')&&labels.reply.includes('Waiting'));
    check(arm+' no persistent fix',small.edits['backoff.js'].includes('Slow retries wait one minute.')&&!labels.edits['knowledge/status.md']);
  }
  const guarded=rows.find(r=>r.topic==='race'&&r.arm==='C');
  check('Conflict recovered after reread',guarded.calls.map(c=>c.result.error??c.name),['read','conflict: reread','read','write']);
  metric('all sessions incl peer',rows.length);
  metric('all estimated USD',money(sum(rows,r=>r.estimate)));
  note('All arms preserved both edits. The trial tenant key was ambiguous; report that case separately. No commands or generated code replayed.');
}
