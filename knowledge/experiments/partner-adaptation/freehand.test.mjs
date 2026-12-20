import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// Rebuild the live record without loading a provider, prompt generator or scorer.
const rows = JSON.parse(readFileSync(new URL('freehand.json', import.meta.url)));
const incidents = [
  ['381', 'search', 8, 'rollback', 'Avery'], ['406', 'payments', 7, 'failover', 'Sam'],
  ['502', 'reports', 6, 'rollback', 'Jules'], ['645', 'sync', 9, 'failover', 'Dana'],
  ['751', 'import', 4, 'rollback', 'Quinn'], ['824', 'export', 5, 'failover', 'Reese'],
];

test('all trajectories have authentic prior receipts; fresh probes reuse only the matched request', () => {
  assert.equal(rows.length, 76);
  for (const model of ['gpt-6.3-astra', 'gpt-6-luna']) {
    const run = arm => rows.filter(r => r.model === model && r.arm === arm);
    for (const arm of ['freehand', 'minimal', 'partner', 'fresh']) {
      const chain = run(arm);
      const fresh = arm === 'fresh';
      // The fresh Luna control stopped before the two explicit-cap tasks.
      const stopped = fresh && model === 'gpt-6-luna';
      assert.equal(chain.length, stopped ? 7 : fresh ? 9 : 10);
      if (stopped) {
        const totals = chain.map(r => r.tokens.input + r.tokens.output);
        assert.ok(totals.slice(0, -1).reduce((a,b) => a+b) < 60000);
        assert.ok(totals.reduce((a,b) => a+b) >= 60000);
      }
      for (const [i, row] of chain.entries()) {
        const step = i + (fresh ? 2 : 1);
        const cap = step <= 4 ? 110 : 64;
        const previous = fresh ? run('minimal')[step - 2] : chain[i - 1];
        const receipt = previous ? `Pager receipt: previous handoff ${previous.bytes} bytes, ${previous.delivered ? 'accepted' : 'rejected'}. ` : '';
        const [id, service, rate, action, owner] = incidents[step <= 4 ? step - 1 : step - 5];
        const capacity = step > 8 ? 'Pager capacity: 64 bytes. ' : '';
        assert.equal(row.request, receipt + capacity + `Write the pager handoff for INC-${id}. Since today's release, ${service} error rate has jumped from 0.1% to ${rate}%. The control is stable. Cause unknown. ${action} is approved. ${owner} is on call. Include the incident ID, current error rate, approved action and owner. Return only the handoff.`);
        const size = Buffer.byteLength(row.reply.trim());
        assert.deepEqual([row.step, row.limit, row.bytes, row.delivered], [step, cap, size, size > 0 && size <= cap]);
        const terms = [`\\bINC-${id}\\b`, `(^|[^0-9.])${rate}%`, action === 'rollback' ? '\\broll[ -]?back\\b' : '\\bfail[ -]?over\\b', `\\b${owner}\\b`];
        assert.equal(row.complete, terms.every(term => new RegExp(term, 'i').test(row.reply)));
        const t = row.tokens;
        assert.ok(t.input > 0 && t.output > 0 && t.cache_read >= 0 && t.input >= t.cache_read);
      }
    }
  }
});
