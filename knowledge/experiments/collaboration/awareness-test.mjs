import assert from 'node:assert/strict';
import pilot from './awareness-pilot.json' with { type: 'json' };
import { presence, score } from './awareness.mjs';

const plans = [
  {sections:['standard','kite'],intent:'Check standard and Kite'},
  {sections:['standard','cedar'],intent:'Check standard and Cedar'},
];
assert.deepEqual(presence('blind',plans), [null,null]);
assert.deepEqual(presence('document',plans)[1],{actor:'Claude',document:'retention.md'});
for (const arm of ['intent','coordinated']) {
  const got = presence(arm,plans);
  assert.deepEqual(got[0].sections,plans[1].sections);
  assert.equal(got[1].intent,plans[0].intent);
}
const common = { section:'standard', days:14 };
const kite = { section:'kite', days:30 }, cedar = { section:'cedar', days:21 };
for (const order of [[0,1],[1,0]]) {
  const overlapping = [[common,kite],[common,cedar]];
  const raw = score(overlapping,false,order);
  assert.equal(raw.result.standard,'1414');
  assert.deepEqual(raw.duplicates,['standard']);
  assert(!raw.complete);
  const guard = score(overlapping,true,order);
  assert(guard.complete);
  assert.deepEqual(guard.rejected,['standard']);
  assert(score([[common,kite],[cedar]],false,order).complete);
  assert.deepEqual(score([[kite],[cedar]],true,order).wrong,['standard']);
  const contested = score([[common,kite],[{section:'standard',days:30},cedar]],true,order);
  assert(!contested.complete);
  assert.deepEqual(contested.conflicts,['standard']);
}
console.log('PASS: visibility, leave, duplicate, stale and conflicting edits, missing work, both delivery orders');

// Replay the measured edits with and without section checks. No CLI calls.
// This verifies the merge mechanics, not that future writers choose the same edits.
const outcomes = {
  blind: ['1414','14'],
  document: ['1414','14'],
  intent: ['7','7'],
  coordinated: ['14','14'],
};
for (const arm of Object.keys(outcomes)) {
  const {rounds} = pilot.find(r => r.arm === arm);
  const patches = rounds.find(r => r.stage === 'patch').responses.map(r => r.answer.edits);
  for (const order of [[0,1],[1,0]]) {
    for (const guarded of [false,true]) {
      const expected = outcomes[arm][Number(guarded)];
      const result = score(patches,guarded,order);
      assert.deepEqual(result.result, {standard:expected,kite:'30',cedar:'21',archive:'90'});
      assert.equal(result.complete,expected==='14');
    }
  }
  const usage = rounds.flatMap(r => r.responses);
  const inputs = usage.reduce((n,r) => n+r.input,0);
  console.log(`${arm}: standard days (raw/guarded) ${outcomes[arm].join('/')}, ${usage.length} CLI invocations, ${inputs} input tokens`);
}
