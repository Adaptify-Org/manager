// Did a real test failure get a hint on its first return? Two archived detector trials.
import {isDeepStrictEqual} from 'node:util';

// The denominator comes from the independent preflight, never from who got a hint.
// This measures delivery, not whether a hint was read or worth the interruption.
export function score(rows) {
  let failures = 0, onTime = 0, hints = 0, late = 0, repeats = 0, falseAlarms = 0;
  for (const {failed, deliveries} of rows) {
    if (typeof failed !== 'boolean' || !Array.isArray(deliveries) || !deliveries.length || !deliveries.every(x => typeof x === 'boolean')) {
      throw Error('Missing preflight or delivery evidence');
    }
    const count = deliveries.filter(Boolean).length;
    hints += count;
    repeats += Math.max(0, count - 1);
    if (!failed) falseAlarms += count;
    else {
      failures++;
      if (deliveries[0]) onTime++;
      else if (count) late++;
    }
  }
  return {failures, onTime, hints, late, repeats, falseAlarms, missed: failures - onTime};
}

export default function ({input, check, metric, note}) {
  const dir = 'knowledge/experiments/lab/failure/';
  input(dir+'plan.md');
  input(dir+'followup.md');
  const baseline = new Map(), result = {};
  for (const [label, folder] of [['original', 'records'], ['revised', 'compound']]) {
    const rows = ['regression','migration','uncertain','green'].map(topic => {
      const r = JSON.parse(input(`${dir}${folder}/${topic}-H.json`));
      const failed = r.pre.startsWith('exit=1\n--- FAIL: TestInboxRetryWindow (');
      if (r.topic !== topic || r.arm !== 'H' || r.status !== 'success' || !r.calls.length ||
          !(failed || /^exit=0\nok\s+manager\/internal\/inbox\b/.test(r.pre)) ||
          !r.start || !r.task || !r.model || !r.system || !/^exit=[01]\n/.test(r.post)) throw Error('Incomplete detector evidence: '+topic);
      const setup = [r.start, r.task, r.system, r.model, failed];
      if (folder === 'records') baseline.set(topic, setup);
      else if (!isDeepStrictEqual(setup, baseline.get(topic))) throw Error('Unmatched starting conditions: '+topic);
      const deliveries = r.calls.map(c => {
        if (c.extra === '') return false;
        if (typeof c.extra !== 'string' || !c.extra.includes('Output reports TestInboxRetryWindow failed.')) throw Error('Unknown hint');
        return true;
      });
      return {topic, failed, deliveries, postPassed:r.post.startsWith('exit=0\n')};
    });
    const s = score(rows);
    check(label+' independently failing inputs', rows.filter(r=>r.failed).map(r=>r.topic), ['regression','migration','uncertain']);
    // Uncertain intent explicitly called for no edits. A red test there is not a failed repair.
    const fixes = rows.filter(r=>['regression','migration'].includes(r.topic));
    const passed = fixes.filter(r=>r.postPassed).length;
    result[label] = {rows, ...s, passed, repairs:fixes.length};
    for (const [key, value] of Object.entries(s)) metric(`${label} ${key}`,value);
    metric(`${label} repair tests passed`,passed);
    metric(`${label} repairs`,fixes.length);
  }
  const pair = describe => [result.original, result.revised].map(describe).join(' → ');
  note(`Original → revised: first-return hints ${pair(s=>`${s.onTime}/${s.failures}`)}. Independent repair checks ${pair(s=>`${s.passed}/${s.repairs}`)}.`);
  note(`On-time hits per hint: ${pair(s=>s.hints ? `${s.onTime}/${s.hints}` : 'unknown (no hints)')}. One passing control each.`);
  note('Archived retry-window trials, feedback arms only. A hint is not proof of attention or a better repair.');
  return result;
}
