import assert from 'node:assert/strict';
import pilot from './realtime-pilot.json' with {type:'json'};
import {room} from './realtime.mjs';

for (const run of pilot) {
  const test = room();
  let duplicates = 0;
  for (const {i,actions,results,leave} of run.log) {
    if (leave) { test.leave(i); continue; }
    const reply = test.call(i,actions);
    assert.deepEqual(reply.results,results);
    if (!actions.length && i===1) assert.equal(!!reply.completed.standard,!run.delayed);
    duplicates += results.filter(s=>s==='already completed').length;
  }
  assert.equal(duplicates,run.delayed ? 1 : 0);
  assert.deepEqual(test.snapshot().completed,run.completed);
  assert.equal(Object.keys(run.completed).length,3);
  assert.deepEqual(test.result().result,{standard:'14',kite:'30',cedar:'21',archive:'90'});
  console.log(`PASS: delayed=${run.delayed}, ${duplicates} duplicates, 3 verified edits`);
}
const test=room();
const claim={section:'standard',action:'claim'};
const edit={section:'standard',action:'complete',days:14,evidence:'standard is now 14 days'};
const act=(i,a)=>test.call(i,[a]).results[0];
assert.equal(act(0,claim),'claimed');
assert.equal(act(1,edit),'owned by peer');
assert.equal(act(0,{...claim,action:'release'}),'released');
assert.equal(act(0,claim),'claimed');
test.leave(0);
assert.throws(()=>act(0,edit));
assert.equal(act(1,{...edit,evidence:'unknown'}),'invalid evidence');
assert.equal(act(1,edit),'completed');
assert.equal(act(1,{...edit,days:10}),'conflict: review required');
assert.equal(test.snapshot().completed.standard.days,14);
