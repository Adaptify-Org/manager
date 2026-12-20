import { test } from 'node:test';
import assert from 'node:assert/strict';
import { recall } from './sequence.mjs';

test('accumulate only corrections already seen in the incident scope', () => {
  assert.equal(recall([], 'incident'), '');
  assert.equal(recall(['concise'], 'incident'), 'Incident feedback x1: recommendation first, one key reason');
  const seen = ['concise', 'brief'];
  assert.equal(recall(seen, 'incident'), 'Incident feedback x2: decision first, one reason, 45 words max');
  assert.equal(recall(seen, 'education'), '');
  assert.equal(recall(seen, undefined), '');
});

test('policy replacement excludes superseded evidence from the count', () => {
  const seen = ['concise','brief','evidence'];
  assert.equal(recall(seen, 'incident'), 'Incident feedback x1: measurements first, distinguish hypothesis from fact');
  assert.equal(recall([...seen,'brief'], 'incident'), 'Incident feedback x1: decision first, one reason, 45 words max');
  assert.throws(() => recall([...seen,'invalid'], 'incident'));
});

// Audit the frozen trial without a provider. Numeric checks only: a short
// response can still be incorrect. See the report for the manual rubric.
import { readFileSync } from 'node:fs';
const rows = JSON.parse(readFileSync(new URL('longitudinal.json',import.meta.url)));
const timeline = [
  ['baseline','concise'],['unrelated'],['after-one','brief'],['after-two'],
  ['transfer','evidence'],['reversal'],['unrelated-again'],['withdrawn'],
];
const words = text => text.replace(/\[\[adapt:.*?\]\]\s*$/,'').split(/\s+/u)
  .filter(word => /[\p{L}\p{N}]/u.test(word)).length;

test('35 observations form continuous histories without cross-episode replay or future feedback', () => {
  assert.equal(rows.length,35);
  for (const arm of ['fixed','signature','edda','reminder']) {
    const run = rows.filter(row => row.arm === arm);
    const reminderOnly = arm === 'reminder';
    const events = reminderOnly ? ['concise','brief'] : [];
    let rev = 0, cue = 'base', index = 0;
    for (const [episode, correction] of timeline) {
      if (reminderOnly && !['after-two','transfer'].includes(episode)) continue;
      for (const follow of correction && !reminderOnly ? [false,true] : [false]) {
        const row = run[index++];
        assert.deepEqual([row.episode,row.follow,row.before,row.sent],[episode,follow,rev,cue]);
        assert.ok(follow ? row.history>0 : row.history===0);
        const scope = episode.startsWith('unrelated') ? 'education' : 'incident';
        const eligible = !follow && (arm==='edda'||reminderOnly) && episode!=='withdrawn';
        assert.equal(row.hint, eligible ? recall(events,scope) : '');
        if (row.after!==rev) {
          assert.ok(arm==='edda'||arm==='signature');
          assert.equal(row.after,rev+1);
          assert.ok(row.reply.endsWith(`[[adapt:${row.next}:feedback]]`));
        } else assert.equal(row.next,cue);
        rev=row.after; cue=row.next;
        if (follow) events.push(correction);
      }
    }
    assert.equal(index,run.length);
  }
});

test('recount handoffs and check unrelated instructions', () => {
  for (const arm of ['fixed','signature','edda','reminder']) {
    const run = rows.filter(row => row.arm===arm);
    const tasks = run.filter(row => !row.follow);
    for (const row of tasks.filter(row => row.episode.startsWith('unrelated'))) {
      assert.deepEqual(row.reply.match(/^\d+\./gm), ['1.','2.','3.']);
    }
    const totals = ['input','cache_read','output'].map(k => run.reduce((sum,row) => sum + row.tokens[k],0));
    const lengths = Object.fromEntries(tasks.map(row => [row.episode,words(row.reply)]));
    console.log(arm, 'input/cache/output:', totals, 'words:', lengths);
    const cap = tasks.filter(row => ['after-two','transfer'].includes(row.episode));
    assert.equal(cap.length,2);
    for (const row of cap) assert.equal(words(row.reply)<=45, ['edda','reminder'].includes(arm));
  }
});
