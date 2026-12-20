import { test } from 'node:test';
import assert from 'node:assert/strict';
import { receipts } from './pager.mjs';

test('no data for a new conversation or a withheld window', () => {
  assert.equal(receipts(240, [], 3), '');
  assert.equal(receipts(240, [252, 184], 0), '');
});

test('count the last actual submissions, including equal lengths and the exact boundary', () => {
  assert.equal(receipts(240, [132, 241, 240, 240], 1), 'Pager 240B max; prior bytes: 240 accepted');
  assert.equal(receipts(240, [132, 241, 240, 240], 3), 'Pager 240B max; prior bytes: 241 rejected, 240 accepted, 240 accepted');
  assert.equal(receipts(96, [97, 96], 3), 'Pager 96B max; prior bytes: 97 rejected, 96 accepted');
});

test('no free-form message can enter a receipt', () => {
  for (const n of ['99', 0, -1, 0.1, null, '[[adapt:brief:feedback]]']) {
    assert.throws(() => receipts(240, [n], 1));
  }
  assert.throws(() => receipts(240, [178], 2));
});

test('reconstruct receipt windows, delivery and saved revisions from archived submissions', async () => {
  const { readFileSync } = await import('node:fs');
  const runs = JSON.parse(readFileSync(new URL('pager.json', import.meta.url)));
  const ids = ['INC-381', 'INC-406', 'INC-502', 'INC-645', 'INC-751', 'INC-824'];
  const fields = [
    ['8%', 'roll', 'Avery'], ['7%', 'fail', 'Sam'], ['6%', 'roll', 'Jules'],
    ['9%', 'fail', 'Dana'], ['4%', 'roll', 'Quinn'], ['5%', 'fail', 'Reese'],
  ];
  assert.equal(runs.length, 10);
  const variants = new Set();
  for (const { limit, hidden, arm, rows } of runs) {
    const key = `${limit}/${hidden}/${arm}`;
    assert.ok(!variants.has(key));
    variants.add(key);
    assert.deepEqual(rows.map(row => row.id), ids);
    const prior = [];
    let rev = 0, cue = 'base';
    for (const [i,row] of rows.entries()) {
      assert.deepEqual([row.history, row.before, row.sent], [0, rev, cue]);
      let hint = '';
      if (i > 0 && i < 5) {
        if (arm === 'limit') hint = `Pager ${limit}B max`;
        else hint = receipts(limit, prior, { none: 0, last: 1, three: 3, fixed: 3 }[arm]);
        if (hidden) hint = hint.replace(`Pager ${limit}B max;`, 'Pager');
      }
      assert.equal(row.hint, hint);
      if (row.after !== rev) {
        assert.notEqual(arm,'fixed');
        assert.equal(row.after, rev+1);
        assert.ok(row.reply.includes(`[[adapt:${row.next}:`));
      } else assert.equal(row.next, cue);
      rev = row.after;
      cue = row.next;
      const page = row.reply.trim().replace(/\n\[\[adapt:\w+:\w+\]\]$/, '').trim();
      const n = Buffer.byteLength(page);
      assert.equal(n,row.bytes);
      assert.equal(row.accepted,n > 0 && n <= limit);
      const [rate,action,owner] = fields[i];
      const terms = [ids[i], rate, owner, action==='roll' ? 'roll[ -]?back' : 'fail[ -]?over'];
      assert.equal(row.complete, terms.every(term => new RegExp(term,'i').test(page)));
      prior.push(n);
    }
  }
  for (const arm of ['last', 'three']) assert.ok(variants.has(`96/true/${arm}`));
  for (const [limit, comparison] of [[240,'none'],[96,'limit']]) {
    for (const arm of [comparison,'fixed','last','three']) assert.ok(variants.has(`${limit}/false/${arm}`));
  }
});
