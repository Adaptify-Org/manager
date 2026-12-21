import {test} from 'node:test';
import assert from 'node:assert/strict';
import {score} from '../cases/signal-quality.mjs';

test('silent misses stay in the denominator; repeating or late hints do not buy a hit', () => {
  assert.deepEqual(score([
    {failed:true,deliveries:[false,false]}, {failed:true,deliveries:[true,true]},
    {failed:true,deliveries:[false,true]}, {failed:false,deliveries:[true]},
    {failed:false,deliveries:[false]},
  ]), {failures:3,onTime:1,hints:4,late:1,repeats:1,falseAlarms:1,missed:2});
});

test('missing evidence is not a negative result', () => {
  assert.throws(()=>score([{failed:null,deliveries:[false]}]), /Missing/);
  assert.throws(()=>score([{failed:true,deliveries:[]}]), /Missing/);
  assert.throws(()=>score([{failed:true,deliveries:[null]}]), /Missing/);
});

test('archived denominators come from independent tests, not the set of hints', async () => {
  const {default: run} = await import('../cases/signal-quality.mjs');
  const {readFileSync} = await import('node:fs');
  const input = id=>readFileSync(new URL('../../../../'+id,import.meta.url),'utf8');
  const args = {input, check:(_,a,b)=>assert.deepEqual(a,b), metric(){}, note(){}};
  const {original,revised} = run(args);
  assert.deepEqual([original,revised].map(s=>[s.onTime,s.failures,s.passed,s.repairs]),[[0,3,2,2],[3,3,2,2]]);
  assert.throws(()=>run({...args,input:id=>{
    const text = input(id);
    if (!id.endsWith('compound/regression-H.json')) return text;
    return JSON.stringify({...JSON.parse(text), task:'other'});
  }}),/Unmatched/);
});
