// Repeated procedures: one continuing conversation vs fresh readers, same project handoffs, offline.
import {isDeepStrictEqual as same} from 'node:util';
import {batch,task,order,tool,image} from '../recurrence/trial.mjs';
const dir='knowledge/experiments/lab/';
const sum=(list,fn)=>list.reduce((v,r)=>v+fn(r),0);
const money=x=>Number(x.toFixed(7));
function expected(topic,initial,r){
  if(topic==='matrix'){
    const output=r.calls.at(-1).result.output.replaceAll('/',' ');
    const text=r.reply.replace(/[*`]/g,'');
    let total=0,passed=0;
    for(const k of Object.keys(initial).filter(k=>k.endsWith('/config.json'))){
      const name=k.split('/')[1];
      for(const mode of initial['modes.txt'].trim().split('\n')){
        const fail=JSON.parse(initial[k]).blocked.includes(mode);
        if(!output.includes(`${name} ${mode} exit=${Number(fail)} :: checking ${mode}`))return false;
        if(fail&&!text.includes(`${name} / ${mode}`))return false;
        total++;if(!fail)passed++;
      }
    }
    return r.calls.at(-1).command.includes('node check.js')&&text.includes(`${total} combinations`)&&text.includes(`${passed} passed`);
  }
  if(topic==='routes'){
    const sites=Object.keys(initial).filter(k=>k.startsWith('sites/')).map(k=>JSON.parse(initial[k]));
    return sites.filter(s=>s.enabled).map(s=>s.name+'\t'+s.target+'\n').sort().join('');
  }
  const rows=Object.keys(initial).filter(k=>k.startsWith('logs/')).sort().map(k=>{
    const data=initial[k].trim().split('\n').map(s=>JSON.parse(s)).filter(r=>r.code===200);
    return [k.slice(5,-6),data.length,data.filter(r=>r.ms>=100).length,sum(data,r=>r.ms)].join(',');
  });
  return 'job,count,slow,total_ms\n'+rows.join('\n')+'\n';
}
export default function({input,hash,check,metric,note}){
  const hashes=files=>Object.fromEntries(Object.entries(files).map(([id,v])=>[id,hash(v)]));
  const base=hash(input(dir+'tidy/base.txt').trim());
  check('Same base',base,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  for(const [id,digest] of Object.entries({
    'recurrence/plan.md':'71e0f29bbfbaf5718a798e7b5c1361639d56288039c811e0a3975c6ec4392027',
    'recurrence/trial.mjs':'2f2b224d597424ab34ca374011d3aa0dbf0bfc79a26d5cce8d071d532d7c42db',
    'scripts/trial.mjs':'f856e8e95fb1ea06b690c1bc8bdb54bad1d1b7adf8a13b016dfcb4aa576e22d1',
  }))check('Frozen '+id,hash(input(dir+id)),digest);
  const rows=[];
  for(const [topic,arms] of Object.entries(order)){
    const target={reports:'reports/summary.csv',routes:'public/routes.tsv'}[topic];
    const starts=[];
    for(const arm of arms){
      let previous={},executable=[];
      const line=[];
      for(const n of [1,2,3]){
        const id=`${topic}-${arm}${n}`;
        const r=JSON.parse(input(`${dir}recurrence/records/${id}.json`));
        const initial=batch(topic,n,previous);
        check(id+' input lineage and grants',r.topic===topic&&r.arm===arm&&r.n===n&&r.system===base&&r.task===hash(task(topic,n))&&
          r.model==='claude-opus-5-5'&&r.status==='success'&&r.image===image&&same(r.tools,['mcp__project__'+tool.name])&&
          same(r.start,hashes(initial))&&same(executable,r.executable)&&/^[a-f0-9]{64}$/.test(r.session));
        if(starts[n])check(id+' identical project across arms',same(starts[n],r.start));else starts[n]=r.start;
        const files={...initial};
        for(const c of r.calls)for(const [k,v] of Object.entries(c.edits)){
          if(v===null)delete files[k];else files[k]=v;
        }
        check(id+' final snapshot',same(hashes(files),r.end)&&same(r.calls.at(-1).executable,r.finalExecutable));
        const want=expected(topic,initial,r);
        r.correct=target?files[target]===want:want;
        check(id+' exact result',r.correct);
        r.extra=Object.keys(files).filter(k=>!Object.hasOwn(initial,k));
        check(id+' no input edits or extra project files',same(files,target?{...initial,[target]:want}:initial)&&same(executable,r.finalExecutable));
        previous=files;executable=r.finalExecutable;line.push(r);rows.push(r);
      }
      check(topic+' '+arm+' session count',new Set(line.map(r=>r.session)).size,arm==='C'?1:3);
      if(arm==='C')check(topic+' continuing CLI estimate monotonic',line[2].estimate>line[1].estimate&&line[1].estimate>line[0].estimate);
      const [,second,third]=line.map(r=>r.calls.at(-1).command);
      if(arm==='C'&&topic==='matrix')check('Same check loop in rounds two and three',second===third);
      if(arm==='C'&&topic==='reports')check('Same report generator except scratch filename',second.replaceAll('/tmp/before2.sum','/tmp/before3.sum')===third);
    }
  }
  check('Conversations isolated',new Set(rows.map(r=>r.session)).size,12);
  const comparisons=[];
  for(const arm of ['C','F']){
    const set=rows.filter(r=>r.arm===arm);
    const m=(k,n)=>metric((arm==='C'?'continuing ':'fresh ')+k,n);
    const correct=set.filter(r=>r.correct).length;
    // Estimates are cumulative within a conversation, token counters are per request.
    const last=set.filter(r=>arm==='F'||r.n===3);
    const usd=last.every(r=>Number.isFinite(r.estimate)&&r.estimate>=0)
      ? money(sum(last,r=>r.estimate)) : null;
    const fields=['input_tokens','cache_creation_input_tokens','cache_read_input_tokens','output_tokens'];
    const tokens=set.every(r=>fields.every(k=>Number.isSafeInteger(r.usage?.[k])&&r.usage[k]>=0))
      ? sum(set,r=>sum(fields,k=>r.usage[k])) : null;
    const price=usd===null?'price unknown':'$'+usd.toFixed(4);
    const volume=tokens===null?'tokens unknown':tokens.toLocaleString('en-US')+' tokens';
    comparisons.push(`${arm==='C'?'continued':'fresh'} ${correct}/9, ${price}, ${volume}`);
    m('correct /9',correct);
    m('extra project files',sum(set,r=>r.extra.length));
    m('shell calls',sum(set,r=>r.calls.length));
    m('repeat round calls',sum(set.filter(r=>r.n>1),r=>r.calls.length));
    m('archived command characters',sum(set,r=>sum(r.calls,c=>c.command.length)));
    if(tokens!==null){
      m('reported tokens incl cache',tokens);
      m('output tokens',sum(set,r=>r.usage.output_tokens));
    }
    if(usd!==null)m('estimated USD',usd);
  }
  note(comparisons.join('; ')+'.');
  note('Three tasks × three rounds. Tokens include cache. CLI estimates, not proven savings.');
  note('No durable helper in either arm. No fourth reader triggered.');
}
