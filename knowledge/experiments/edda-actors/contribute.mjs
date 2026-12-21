// Two small deterministic analyses of published experiment tables. No
// generated prose, provider, transcript, file access or inbox access.
import {json} from 'node:stream/consumers';
const packet = await json(process.stdin);
const table = (name, header) => {
  const doc = packet.documents.find(d => d.source.endsWith('/' + name));
  if (!doc) return;
  const lines = doc.markdown.split(/\r?\n/);
  const start = lines.findIndex(l => l.startsWith('| ' + header + ' |'));
  if (start === -1) return;
  const rows = [];
  for (const l of lines.slice(start+2)) {
    if (!l.startsWith('|')) break;
    rows.push(l.split('|').slice(1,-1).map(s => s.trim()));
  }
  return {rows, ref: {source: doc.source, revision: doc.revision, from: start+1, to: start+2+rows.length}};
};
function analyze(role) {
  if (packet.id !== 'ownership') return null;
  if (role === 'contrast') {
    const t = table('awareness.md', 'What the writers could see');
    if (!t) return null;
    const outcomes = t.rows.filter(r => r.length === 4 && /sections and intent|peer name and document/.test(r[0]));
    const intent = outcomes.find(r => /sections and intent/.test(r[0]));
    const name = outcomes.find(r => /peer name and document/.test(r[0]));
    if (!intent || !name || intent[1] === name[1]) return null;
    return {kind:'challenge', text:`The table records submissions, not motives. With names alone: ${name[1]}. With sections and intent: ${intent[1]}. Did both hold back deliberately? The table cannot tell us.`, evidence:[t.ref]};
  }
  if (role === 'order') {
    const t = table('commitments.md', 'Planning requests processed');
    if (!t || t.rows.length !== 2 || t.rows.some(r => r.length !== 4)) return null;
    const owners = t.rows.map(r => [1,2].filter(i => r[i].split(', ').includes('standard')));
    if (owners.some(a => a.length !== 1) || owners[0][0] === owners[1][0] || t.rows[0][3] !== t.rows[1][3]) return null;
    return {kind:'refine', text:`Reversing the same requests changed who submitted the standard edit, but both final tables were ${t.rows[0][3]}. Record who took responsibility separately from the result.`, evidence:[t.ref]};
  }
  throw new Error('Unknown local analysis');
}
const result = analyze(process.argv[2]);
console.log(JSON.stringify(result && {id:packet.id, base:packet.base, ...result}));
