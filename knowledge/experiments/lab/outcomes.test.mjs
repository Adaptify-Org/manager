import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {lines} from './view.mjs';
import review from './cases/review.mjs';
import recurrence from './cases/recurrence.mjs';

const input = id => readFileSync(new URL('../../../'+id, import.meta.url), 'utf8');
function replay(run, read=input) {
  const metrics = {}, notes = [];
  run({input:read, hash:text=>createHash('sha256').update(text).digest('hex'),
    check:(label,actual,expected=true)=>assert.deepEqual(actual,expected,label),
    metric:(k,v)=>{metrics[k]=v;}, note:n=>notes.push(n)});
  return {metrics,notes};
}

test('review cost includes incorrect attempts; missing prices do not become zero', () => {
  const {metrics,notes} = replay(review,id=>{
    if (!id.endsWith('results.jsonl')) return input(id);
    return input(id).trim().split('\n').map(line=>{
      const r=JSON.parse(line);
      if (r.arm==='solo' && r.case==='clean') r.answer='BLOCKED';
      if (r.arm==='required' && r.case==='flawed') r.usd=null;
      return JSON.stringify(r);
    }).join('\n');
  });
  assert.equal(metrics['solo estimated USD per correct verdict'],0.021654);
  assert.equal(metrics['required estimated USD'],undefined);
  assert.match(notes[0],/price unknown/);
});

test('continuation totals count cumulative prices once and mark incomplete usage unknown', () => {
  const {metrics,notes}=replay(recurrence,id=>{
    if (!id.endsWith('reports-F2.json')) return input(id);
    const r=JSON.parse(input(id)); r.estimate=null; delete r.usage.cache_read_input_tokens;
    return JSON.stringify(r);
  });
  assert.equal(metrics['continuing estimated USD'],0.4196122);
  assert.equal(metrics['continuing reported tokens incl cache'],151433);
  assert.equal(metrics['fresh estimated USD'],undefined);
  assert.equal(metrics['fresh reported tokens incl cache'],undefined);
  assert.match(notes[0],/fresh 9\/9, price unknown, tokens unknown/);
});

test('notes stay separate from replay checks; failed results do not get a headline', () => {
  const data = {cases:[{name:'review',result:{ok:false,notes:['unverified result'],labels:[['key',false]],total:1,passed:0}}],
    sources:[], actors:[], documents:{}, recent:[], localNote:'Missed a root\x1b'};
  const text=lines(data).join('\n');
  assert.match(text,/Missed a root[^]*Latest replay failed[^]*0\/1 passed/);
  assert.doesNotMatch(text,/unverified result|\x1b/);
});
