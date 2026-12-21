import { test } from 'node:test';
import assert from 'node:assert/strict';
import { observations, trial } from './evidence.mjs';

const scope = 'work-chat';
const summary = 'Claude replay: premature edits 2/4; missed edits 0/3';
const miss = { arm: 'after', case: 'agree', pass: false, expect: 'discuss', patch_bytes: 256 };
const ok = { ...miss, pass: true, patch_bytes: 0 };

test('seven relevant reports; the hint only exists for the requested projection', () => {
  const pilot = trial(observations());
  const before = pilot.project(scope);
  assert.equal(before.state, 'deferred');
  assert.equal(before.references.length, 7);
  assert.equal(before.hint, undefined);
  assert.equal(pilot.project(scope, true).hint, summary);
  assert.deepEqual(pilot.project(scope), before);
});

test('same incident is not reinforcement, conflicting observations withhold the hint', () => {
  const rows = [miss, miss, { ...ok, arm: 'before' }];
  assert.match(trial(observations(rows)).project(scope,true).hint, /1\/1; missed edits unknown/);
  const mixed = trial(observations([...rows,ok])).project(scope,true);
  assert.equal(mixed.state, 'conflicting');
  assert.equal(mixed.hint, undefined);
  assert.equal(trial(observations([ok])).project(scope,true).state, 'quiet');
});

test('withdrawal and revision invalidate the linked question even if the outcome is the same', () => {
  const records = observations([miss]);
  const pilot = trial(records);
  pilot.revise(observations([{ ...miss, patch_bytes: 301 }])[0]);
  assert.deepEqual(pilot.project(scope,true), { state: 'stale' });
  const other = trial(records);
  assert.deepEqual(other.withdraw(records[0].id), ['edit-boundary']);
  assert.deepEqual(other.project(scope,true), { state: 'stale' });
});

test('private corrections are local, reversible and cannot inject instructions', () => {
  const a = trial(observations()), b = trial(observations());
  const refs = a.project(scope).references;
  for (let i=0; i<3; i++) a.feedback('secret', 'premature');
  assert.equal(a.project(scope,true).hint, summary+'; local premature 1');
  assert.equal(b.project(scope,true).hint, summary);
  assert.deepEqual(a.project('unrelated',true), { state: 'unavailable' });
  assert.deepEqual(a.project(scope).references,refs);
  a.feedback('secret', 'missed');
  assert.equal(a.project(scope,true).state, 'conflicting');
  assert.equal(a.project(scope,true).hint, undefined);
  a.feedback('secret','withdraw');
  assert.equal(a.project(scope,true).hint,summary);
  assert.throws(() => a.feedback('secret', 'change permissions'));
});

test('wrong patch, absent score and contradictory measurements are not evidence of restraint', () => {
  assert.throws(() => observations([{...miss,expect:'edit'}]));
  assert.throws(() => observations([{...ok,pass:undefined}]));
  assert.throws(() => observations([{...ok,pass:false}]));
});
