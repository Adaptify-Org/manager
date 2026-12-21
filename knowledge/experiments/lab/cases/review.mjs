// Did a second opinion change a decision? Two separate archived comparisons, no inference.
export default function ({input, check, metric, note}) {
  const dir = 'knowledge/experiments/';
  const rows = input(dir+'goldfish/results.jsonl').trim().split('\n').map(line=>JSON.parse(line));
  input(dir+'goldfish/pilot.py');
  const key = {clean:'READY', flawed:'BLOCKED'};
  const results = {};
  for (const arm of ['solo','required']) {
    const pair = rows.filter(r=>r.arm===arm);
    check(arm+' same two plans',pair.map(r=>r.case).sort(),Object.keys(key));
    check(arm+' reviewer usage included',pair.every(r=>r.reviewed===(arm==='required') && r.tokens.length===(r.reviewed?2:1)));
    const correct = pair.filter(r=>r.answer.split('\n')[0].replaceAll('*','').trim().toUpperCase()===key[r.case]).length;
    // Include both plans, regardless of verdict. Unknown cost must not become zero.
    const usd = pair.every(r=>Number.isFinite(r.usd) && r.usd>=0) && pair.length
      ? Number(pair.reduce((n,r)=>n+r.usd,0).toFixed(6)) : null;
    results[arm] = {correct, usd};
    metric(arm+' correct /2',correct);
    if (usd !== null) {
      metric(arm+' estimated USD',usd);
      if (correct) metric(arm+' estimated USD per correct verdict',usd/correct);
    }
  }
  const show = r => `${r.correct}/2 correct, ${r.usd===null?'price unknown':'$'+r.usd.toFixed(6)}`;
  note(`Queue plans: solo ${show(results.solo)}; required review ${show(results.required)}. Estimated totals.`);

  const read = id=>JSON.parse(input(dir+'lab/morning/'+id+'.json'));
  const answers = read('fresh');
  input(dir+'lab/morning/fresh.txt');
  input(dir+'lab/morning/fresh.go.txt');
  const keys = [...'ABCDEFGH'];
  check('Board answer key',Object.keys(answers).sort(),keys);
  for (const variant of ['draft','review']) {
    const r = read('records/fresh-'+variant);
    check('Board '+variant+' complete',r.status==='success' && r.label==='fresh-'+variant && r.model==='claude-opus-5-5');
    check('Board '+variant+' coverage',Object.keys(r.answers).sort(),keys);
    results[variant] = keys.filter(k=>r.answers[k]!==answers[k]);
    metric('Board '+variant+' correct /8',keys.length-results[variant].length);
  }
  const fixed = results.draft.filter(k=>!results.review.includes(k));
  const lost = results.review.filter(k=>!results.draft.includes(k));
  metric('Board corrected',fixed.length);
  metric('Board regressed',lost.length);
  note(`Board: drafts ${8-results.draft.length}/8, with corrections ${8-results.review.length}/8. Corrected ${fixed.length}, regressed ${lost.length}.`);
  note('Two plans per condition and one Board exercise per condition. Different models and checks. No pooled benefit or full root price.');
  return results;
}
