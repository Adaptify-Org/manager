// No documents are opened here. Link targets are IDs in the supplied snapshot.
import { createHash } from 'node:crypto';
import { pathToFileURL } from 'node:url';
import { json } from 'node:stream/consumers';
const [, , api, role, query] = process.argv;
const { createWorkspace } = await import(pathToFileURL(api));
const documents = await json(process.stdin);
const root = 'knowledge/decisions/lazy-swarm.md';
const log = 'knowledge/experiments/collaboration/manager-board-events.json';
const events = JSON.parse(documents[log]);
const workspace = createWorkspace(Object.entries(documents).map(([id, body]) => ({
  id, revision: createHash('sha256').update(body).digest('hex').slice(0, 12),
  ...(id.endsWith('.md') ? {markdown: body} : {paragraphs: id === log
    ? events.map(e => [e.actor, e.kind, e.scope, e.text].filter(Boolean).join(' ')) : [body]}),
})));
const short = id => id.split('/').at(-1);
const seen = new Set();
function branch(id, prefix = '', connector = '') {
  const node = workspace.read(id);
  console.log(prefix + connector + (seen.has(id) ? '↩ ' : '') + short(id));
  if (!node || seen.has(id)) return;
  seen.add(id);
  const children = node.references.filter(r => r.status === 'present');
  const indent = prefix + (connector === '' ? '' : connector === '└─ ' ? '   ' : '│  ');
  children.forEach((r, i) => branch(r.id, indent, i === children.length - 1 ? '└─ ' : '├─ '));
}
if (role === 'map') {
  branch(root);
  const {unresolved} = workspace.metrics();
  if (unresolved) console.log(`${unresolved} references outside snapshot or unresolved`);
  console.log(`\nSearch leads, not verified links: ${query}`);
  const hits = workspace.find(query).slice(0, 3);
  if (!hits.length) console.log('No passage matched.');
  for (const hit of hits) {
    const where = hit.line ? `:${hit.line}` : `#${hit.paragraph ?? 1}`;
    console.log(`${hit.id}${where}  ${hit.passage.replace(/\s+/g,' ').slice(0, 216)}`);
  }
} else if (role === 'evidence') {
  const affected = workspace.impact(log);
  console.log(`Historical record: ${log} @ ${workspace.read(log).revision}`);
  if (!affected.some(r => r.id === root)) console.log('No reference path from the design to this record.');
  for (const r of affected) console.log(`↳ ${r.id} · ${r.distance} hop(s)`);
  const refs = new Set(affected.filter(r => r.distance === 1).flatMap(r => workspace.references(r.id))
    .filter(r => r.status === 'present').map(r => r.id));
  for (const [i, event] of events.entries()) {
    if (event.kind !== 'finding') continue;
    const files = [...refs].filter(id => id.endsWith('.go') && event.text.split(/\s+/).includes(short(id)));
    console.log(`Event ${i+1} · ${event.actor}: ${event.text}`);
    if (!files.length) console.log('  No matching source reference in snapshot.');
    for (const file of files) console.log(`  ${file} @ ${workspace.read(file).revision}`);
  }
  console.log('References show where to check, not test results, authorship or live status.');
} else throw new Error('unknown desk role');
