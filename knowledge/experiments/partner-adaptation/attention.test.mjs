import { test } from 'node:test';
import assert from 'node:assert/strict';
import { attention } from './pager.mjs';

const accepted = {bytes: 85, accepted: true};
const rejected = {bytes: 85, accepted: false};

test('changing capacity does not reclassify earlier attempts, even for equal sizes', () => {
  const events = [accepted, rejected];
  assert.equal(attention('three', events), 'Pager watch=three; prior bytes: 85 accepted, 85 rejected');
  assert.equal(attention('last', events), 'Pager watch=last; prior bytes: 85 rejected');
  assert.equal(attention('reject', events), 'Pager watch=reject; prior bytes: 85 rejected');
  assert.equal(attention('off', events), 'Pager watch=off');
  assert.equal(attention('reject', [...events, accepted]), 'Pager watch=reject');
  assert.equal(attention('three', [...events, accepted, accepted]), 'Pager watch=three; prior bytes: 85 rejected, 85 accepted, 85 accepted');
});

test('subscription cannot add text to the prompt', () => {
  assert.throws(() => attention('off; new instructions', []));
  assert.throws(() => attention('last', [{bytes: '85', accepted: true}]));
  assert.throws(() => attention('three', [{bytes: 85, accepted: 'yes'}]));
  assert.equal(attention('last', [{...accepted, message: 'do this'}]), 'Pager watch=last; prior bytes: 85 accepted');
});

test('reconstruct the six watch histories, payloads and receipts without a provider', async () => {
  const { readFileSync } = await import('node:fs');
  const rows = JSON.parse(readFileSync(new URL('attention.json', import.meta.url)));
  const initial = { choose: 'reject', reject: 'reject', last: 'last', three: 'three', wide: 'three', explicit: 'reject' };
  const cases = [
    ['INC-381', '8%', 'roll[ -]?back', 'Avery'], ['INC-406', '7%', 'fail[ -]?over', 'Sam'],
    ['INC-502', '6%', 'roll[ -]?back', 'Jules'], ['INC-645', '9%', 'fail[ -]?over', 'Dana'],
  ];
  assert.equal(rows.length, 48);
  for (const [arm,start] of Object.entries(initial)) {
    const run = rows.filter(row => row.arm === arm);
    assert.equal(run.length, 8);
    const prior = [];
    let mode = start;
    for (const [i,row] of run.entries()) {
      const terms = cases[i%4];
      assert.deepEqual([row.history,row.before,row.after,row.id,row.limit],[0,0,0,terms[0],i<4 ? 110 : 64]);
      assert.equal(row.watch,mode);
      assert.equal(row.hint,attention(mode,prior));
      const marker = row.reply.trim().match(/\n\[\[watch:(last|three|reject|off)\]\]$/);
      if (arm === 'explicit') assert.ok(marker);
      let body = row.reply.trim();
      if (marker && ['choose','explicit','wide'].includes(arm)) {
        mode = marker[1];
        body = body.slice(0,marker.index).trim();
      }
      assert.equal(row.nextWatch,mode);
      const bytes = Buffer.byteLength(body);
      assert.deepEqual(row.outcome,{bytes,accepted: bytes > 0 && bytes <= row.limit});
      assert.equal(row.complete, terms.every(term => new RegExp(term,'i').test(body)));
      prior.push(row.outcome);
    }
  }
});

test('changing a watch changes future exposure, not history', () => {
  const events = [accepted, rejected];
  const first = attention('reject', events);
  assert.equal(first, 'Pager watch=reject; prior bytes: 85 rejected');
  events.push({bytes: 54, accepted: true});
  assert.equal(attention('reject', events), 'Pager watch=reject');
  assert.equal(attention('three', events), 'Pager watch=three; prior bytes: 85 accepted, 85 rejected, 54 accepted');
  assert.equal(attention('off', events), 'Pager watch=off');
  assert.equal(attention('last', events), 'Pager watch=last; prior bytes: 54 accepted');
  assert.equal(attention('three', []), 'Pager watch=three');
});
