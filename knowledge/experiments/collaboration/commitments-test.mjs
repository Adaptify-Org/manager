import assert from 'node:assert/strict';
import { allocate, board } from './commitments.mjs';
import { bulletins } from './awareness.mjs';
import pilot from './commitments-pilot.json' with {type:'json'};

const workers = bulletins.map((bulletin,i) => ({name:`actor-${i}`,source:`bulletin-${i+1}`,bulletin}));
const common = {section:'standard',days:14,evidence:'standard is now 14 days'};
const kite = {section:'kite',days:30,evidence:'Kite is now 30 days'};
const cedar = {section:'cedar',days:21,evidence:'Cedar is now 21 days'};
const requests = [{claims:['standard','kite']},{claims:['standard','cedar']}];
const patch = (...edits) => ({edits,release:[]});
const host = board();
const first = host.claim(workers[0],'standard');
assert.equal(host.claim(workers[1],'standard'),null);
assert.equal(host.confirm(first,common,{standard:'7'}),false);
assert.equal(host.confirm(first,{...common,evidence:'fake'},{standard:'14'}),false);
host.disconnect(workers[0]);
assert.deepEqual(host.receipts(),{});
const second = host.claim(workers[1],'standard');
assert(!host.release(first));
assert(!host.confirm(first,common,{standard:'14'}));
assert(host.confirm(second,common,{standard:'14'}));
assert(!host.confirm(second,common,{standard:'14'}));
assert.equal(host.claim(workers[1],'standard'),null);
assert.equal(host.receipts().standard.actor,workers[1].name);
for (const order of [[0,1],[1,0]]) {
  const attempts = order[0]===0 ? [patch(common,kite),patch(cedar)] : [patch(kite),patch(common,cedar)];
  for (const arrival of [[0,1],[1,0]]) {
    const outcome = allocate(requests,order).submit(attempts,arrival);
    assert(outcome.merged.complete);
    assert.deepEqual(outcome.refused,[]);
    assert.equal(Object.keys(outcome.receipts).length,3);
    const duplicate = allocate(requests,order).submit([patch(common,kite),patch(common,cedar)],arrival);
    assert.equal(duplicate.refused[0].reason,'claimed by peer');
    assert(duplicate.merged.complete);
  }
}
const dropped = allocate(requests,[0,1]).submit([{edits:[kite],release:['standard']},patch(cedar)],[0,1]);
assert.deepEqual(dropped.released,['standard']);
assert(!dropped.merged.complete && !dropped.receipts.standard);
const open = allocate([{claims:[]},{claims:[]}],[0,1]).submit([patch(common,kite),patch(cedar)],[0,1]);
assert(open.merged.complete);
const invalid = allocate(requests,[0,1]).submit([patch({...common,days:12},kite),patch(cedar)],[0,1]);
assert(!invalid.merged.complete && !invalid.receipts.standard);
assert.equal(invalid.abandoned.standard,'Claude');
console.log('PASS: claims, open edits, release, disconnect, stale owner, missed work, evidence and both arrival orders');

// Keep agent choices separate from host enforcement. A correct table after
// refusing a duplicate wouldn't demonstrate that the writers coordinated.
const { planning, cases } = pilot;
assert.equal(cases.length,2);
assert.notEqual(cases[0].owners.standard,cases[1].owners.standard);
for (const {order,owners,submit} of cases) {
  const round = allocate(planning.responses.map(r=>r.answer),order);
  assert.deepEqual(round.owners,owners);
  const result = round.submit(submit.responses.map(r=>r.answer),submit.order);
  assert(result.merged.complete);
  assert.deepEqual(result.refused,[]);
  assert.deepEqual(result.released,[]);
  assert.deepEqual(result.abandoned,{});
  assert.equal(Object.keys(result.receipts).length,3);
  for (const [field,actor] of Object.entries(owners)) assert.equal(result.receipts[field].actor,actor);
  const responses = [...planning.responses,...submit.responses];
  const inputs = responses.reduce((n,r)=>n+r.input,0);
  console.log(`PASS: ${owners.standard} owned standard, 3 receipts, no refusals, ${inputs} input tokens including planning`);
}
