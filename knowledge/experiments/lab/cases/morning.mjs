// Ten studies: offline replay of 20 Opus visits and fresh historical Go probes. No inference.
import {execFileSync} from 'node:child_process';
import {isDeepStrictEqual} from 'node:util';
import {returning} from '../morning/return.mjs';
import {excerpt} from '../morning/excerpt.mjs';

const dir='knowledge/experiments/lab/morning/';
export default async function({edda,input,hash,check,metric,note}) {
  const read=id=>input(dir+id), json=id=>JSON.parse(read(id));
  for(const name of ['plan.md','scoring.md','writer.txt','system.txt','review.txt','incident.txt','once.txt','ongoing.txt',
    'fresh.txt','errata.draft.txt','inputs.py','replay.py','verify.py','probe.go.txt','fresh.go.txt','drift.go.txt','return.mjs','excerpt.mjs',
    '../signals/route.mjs','../follow/desk.mjs']) input(name.startsWith('../')?'knowledge/experiments/lab/'+name.slice(3):dir+name);
  for(const topic of ['replay','needs']) read(topic+'.published.txt');
  const create=await edda();
  const v=JSON.parse(execFileSync('python3',['-B',dir+'replay.py'],{encoding:'utf8',timeout:90000,
    env:{PATH:process.env.PATH,HOME:process.env.HOME,GIT_NO_LAZY_FETCH:'1'}}));
  for(const [key,file] of [['key','key.json'],['fresh','fresh.json'],['drift','drift.json']]) {
    check(`Rebuilt ${key} outcomes`,v[key],json(file));
  }
  const rows={}, score={}, costs={}, totals={};
  const invalid=[], mismatch=[];
  for (const [label,expected] of Object.entries(v.expected)) {
    const r=rows[label]=json(`records/${label}.json`);
    if (r.label!==label || r.exit!==0 || r.status!=='success' || r.model!=='claude-opus-5-5' ||
        !Object.entries(expected).every(([k,val])=>isDeepStrictEqual(val,r[k]))) mismatch.push(label);
    costs[label]=r.estimate;
    for(const [k,val] of Object.entries(r.usage)) totals[k]=(totals[k]||0)+val;
    if(label.startsWith('writer-') || ['review','once','ongoing'].includes(label)) continue;
    const key=v.key[label.split('-')[0]]??v.fresh;
    const valid=r.answers && Object.keys(r.answers).sort().join('')==='ABCDEFGH' && Object.values(r.answers).every(Number.isInteger);
    if(!valid) invalid.push(label);
    const missed=Object.keys(key).filter(k=>!valid || r.answers[k]!==key[k]);
    score[label]={correct:8-missed.length,missed};
  }
  check('Prompt, system, author outputs, documents and model agree',mismatch,[]);
  check('Twenty sessions and fifteen graded submissions', [Object.keys(rows).length,Object.keys(score).length],[20,15]);
  check('Retain the known unscorable submission',invalid,['replay-manual']);
  for(const topic of ['replay','needs']) {
    const budget=Buffer.byteLength(read(topic+'.draft.txt'));
    check(topic+' excerpt unchanged',hash(excerpt(create,v.full,read(topic+'.txt'),budget)),hash(read(topic+'.excerpt')));
    check(topic+' selected control within byte budget',v.selected[topic]<=budget);
  }
  const roles=[rows.once,rows.ongoing];
  check('Only role varies for initial visits',roles[0].prompt===roles[1].prompt && roles[0].system!==roles[1].system &&
    isDeepStrictEqual(roles[0].documents,roles[1].documents) && roles.every(r=>r.tools.includes('mcp__project__follow')));
  const ret=returning(create,hash,v.docs,roles,json('attention.json'));
  check('No notification inferred from reads',ret.zero,[0,0]);
  check('Only a matching fixture gets pointer',JSON.parse(ret.pointer.message),json('pointer.json'));
  check('Same passive and pointer evidence',rows.bare.prompt===rows.passive.prompt && isDeepStrictEqual(rows.passive.documents,rows.pointer.documents));
  const changes=Object.keys(v.drift.old).filter(k=>v.drift.old[k]!==v.drift.current[k]);
  check('Drift measured across both versions',Object.keys(v.drift.old).sort(),Object.keys(v.drift.current).sort());
  metric('voluntary follows',roles.filter(r=>r.choice).length);
  for(const group of ['same','switch']) for(const method of ['prior','query','fallback'])
    metric(group+' '+method,ret.results.filter(x=>x.group===group&&x[method]===x.want).length);
  for(const arm of ['manual','excerpt','draft','source','selected'])
    metric(arm+' correct /16',score['replay-'+arm].correct+score['needs-'+arm].correct);
  for(const label of ['bare','passive','pointer','fresh-draft','fresh-review']) {
    metric(label+' correct /8',score[label].correct);
    if (!label.startsWith('fresh-')) {
      const reads=rows[label].calls.filter(c=>c.completed&&c.action==='read'&&c.returned.includes(c.target));
      metric(label+' source reads',reads.filter(c=>c.target.endsWith('.go')).length);
      metric(label+' note reads',reads.filter(c=>c.target.startsWith('knowledge/')).length);
    }
  }
  metric('stale outcomes /8',changes.length);
  metric('sessions',Object.keys(rows).length);
  metric('reported token categories summed',Object.values(totals).reduce((a,b)=>a+b,0));
  metric('CLI estimate USD',Number(Object.values(costs).reduce((a,b)=>a+b,0).toFixed(6)));
  note('One invalid submission scored zero. CLI estimates are not subscription bills. Source reads unchanged despite voluntary note discovery.');
  return {score,changes,attention:ret.results,totals,costs,invalid};
}
