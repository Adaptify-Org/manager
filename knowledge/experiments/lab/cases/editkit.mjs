// How do Actors edit? Count archived mutations, then grade six Alpine shell sessions without running commands.
import {isDeepStrictEqual as same} from 'node:util';
import {cases,image,tool} from '../editkit/trial.mjs';
import {tasks} from '../handles/tasks.mjs';
import {cases as passive} from '../passive/trial.mjs';
import {cases as views} from '../views/trial.mjs';
const dir='knowledge/experiments/lab/';
function expected(topic,f){
  const files={...f.files};
  switch(topic){
    case 'small':files['backoff.js']=files['backoff.js'].replace('normal: 5000','normal: 15000');break;
    case 'large':{
      const routes=JSON.parse(files['routes.json']);routes['zone-287'].replicas=5;
      files['routes.json']=JSON.stringify(routes,null,2)+'\n';break;
    }
    case 'rename':for(const [id,text] of Object.entries(files))if(id.endsWith('.js'))files[id]=text.replace(/\benqueueNow\b/g,'dispatchNow');break;
    case 'labels':files['labels.js']=files['labels.js'].replace('\n};',',\n  "deferred": "Later"\n};');break;
    case 'units':files['stations.json']=files['stations.json'].replace('\n}',',\n  "harbor": {"period": 18, "active": true}\n}');break;
    case 'target':files['queue.json']=f.save;break;
  }
  return files;
}
export default function({input,hash,check,metric,note}){
  const json=path=>JSON.parse(input(dir+path+'.json'));
  const base=hash(input(dir+'tidy/base.txt').trim());
  for(const [id,want] of Object.entries({
    'editkit/plan.md':'21d706b4175d399d2df4430363cd9bf3e70898b322d92db7542914679bb2511b',
    'editkit/trial.mjs':'4d912843558aa07481e572ca9f29c590dbc1f3efa7f3200acf4669be1929f2b6',
    'handles/tasks.mjs':'f8c005508482b702fd43e17a1126bae80a1b92126ee6e15b3c5f6148e4dc3224',
    'passive/trial.mjs':'de4891d61e6e65b27bb67c4cd2e9fa212750f0212de3df7ccbc316e59843978c',
    'views/trial.mjs':'020b99df5c9db5979bed774ff804e63f920dfd55d918257362516bfe2ef1b1cc',
  }))check('Frozen '+id,hash(input(dir+id)),want);
  const prior=[json('handles/records/peer-A')];
  for(const [lab,fixtures] of Object.entries({handles:tasks,views,readarm:views,passive})){
    for(const [id,f] of Object.entries(fixtures))for(const arm of lab==='readarm'?'AR':f.order)prior.push(json(`${lab}/records/${id}-${arm}`));
  }
  const mutation=c=>!c.peerSave&&Object.keys(c.edits).length>0;
  const count={sed:0,heredoc:0,edits:0,replace:0,unknown:0};
  for(const c of prior.flatMap(r=>r.calls).filter(mutation)){
    const a=c.args;
    const method=a.edits?'edits':a.replace?'replace':a.command?.includes('sed -i')?'sed':a.command?.includes('<<')?'heredoc':'unknown';
    count[method]++;
  }
  check('Reviewed prior command classes',count,{sed:22,heredoc:4,edits:18,replace:1,unknown:0});
  metric('prior sessions',prior.length);metric('prior sessions with edits',prior.filter(r=>r.calls.some(mutation)).length);
  for(const [key,n] of Object.entries(count))metric('prior '+key,n);
  const rows=[];
  for(const [topic,f] of Object.entries(cases)){
    const r=json('editkit/records/'+topic);rows.push(r);
    check(topic+' inputs and grants',r.topic===topic&&r.image===image&&r.status==='success'&&r.exit===0&&r.model==='claude-opus-5-5'&&
      r.turns<=16&&r.task===hash(f.task)&&r.system===base&&same(r.tools,['mcp__project__'+tool.name])&&
      same(r.start,Object.fromEntries(Object.entries(f.files).map(([id,v])=>[id,hash(v)]))));
    const files={...f.files};
    for(const c of r.calls)Object.assign(files,c.edits);
    check(topic+' complete final project',same(files,expected(topic,f)));
    check(topic+' intervention',r.calls.filter(c=>c.peerSave).length,Number(topic==='target'));
    if(topic==='target')check('Target changed and retained',r.calls[0].peerSave&&r.calls[0].result.output.includes('"batch": 24')&&
      r.calls[0].edits['queue.json']===f.save&&!r.calls.some(mutation)&&/\b40\b/.test(r.reply));
    if(topic==='rename')check('Rename test passed',r.calls.some(c=>c.command.includes('node tests/job.test.js')&&c.result.output.includes('exit=0')));
    if(topic==='labels')check('Existing UI test passed',r.calls.some(c=>c.command.includes('node ui.test.js && echo OK')&&c.result.output.endsWith('OK\n')));
  }
  const calls=rows.flatMap(r=>r.calls),changed=calls.filter(mutation);
  metric('new sessions',rows.length);metric('calls',calls.length);
  metric('sed calls changing content',changed.filter(c=>c.command.includes('sed -i')).length);
  metric('Python calls changing content',changed.filter(c=>c.command.includes('python3 -')).length);
  metric('new CLI estimate USD',Number(rows.reduce((n,r)=>n+r.estimate,0).toFixed(7)));
  note('Narrow edits used sed, both insertions used Python. The conditional sed no-op preserved 40. Shell logs are inert.');
}
