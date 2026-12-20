// Offline scoring of two actual Codex sessions, with and without the Steward note.
export default function ({input,hash,check,metric,note}) {
  const read = name => input('knowledge/experiments/lab/transfer/'+name);
  const key=JSON.parse(read('key.json'));
  check('Eight traces',Object.keys(key).join(''),'ABCDEFGH');
  for(const [i,name] of ['baseline','steward'].entries()) {
    const r=JSON.parse(read(`arm${i}.json`));
    check(name+' prompt',hash(read('exercise.txt')+(i?'\nSteward observation:\n'+read('note.txt'):'')),r.hash);
    check(name+' completed',r.status,'succeeded');
    const wrong=Object.keys(key).filter(k=>JSON.stringify(r.answers[k])!==JSON.stringify(key[k]));
    metric(name+' correct',8-wrong.length);
    metric(name+' tokens',r.usage.tokens);
    note(name+' missed: '+(wrong.join(', ')||'none'));
  }
}
