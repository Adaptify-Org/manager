import assert from 'node:assert/strict';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import * as Y from 'yjs';
import { replica } from './replica.mjs';

const edda = process.argv[2];
assert(edda, 'Usage: node trial.mjs EDDA_DIR');
const { createWorkspace } = await import(pathToFileURL(resolve(edda,'tools/verification/workspace.js')));
const sources = [
  {id:'guide.md', markdown:'Earlier general guide: keep offline reports for 14 days.'},
  {id:'notice.md', markdown:'Kite notice: keep offline reports for 30 days.'},
  {id:'access.md', markdown:'Separate write approval required.'},
];
const proposals = [
  {topic:'retention', source:'guide.md', statement:'Keep offline reports for 14 days.'},
  {topic:'retention', source:'notice.md', statement:'Keep offline reports for 30 days.'},
];
const read = (peer,id) => peer.desk({action:'read', id}).page;

// Both writers start at the same revision. Measure lost writes and retries,
// not model cost. Separate files are also a valid alternative to a shared draft.
const edits = proposals.map(p => p.statement+'\n');
let markdown = '', revision = 0, retries = 0;
const stale = edits.map(text => ({base:revision, body:markdown+text}));
for (const edit of stale) markdown = edit.body;
assert.equal(edits.filter(text => markdown.includes(text)).length, 1);
markdown = '';
for (const [i,edit] of stale.entries()) {
  if (edit.base !== revision) { retries++; markdown += edits[i]; }
  else markdown = edit.body;
  revision++;
}
assert.equal(markdown, edits.join(''));
assert.equal(retries,1);
console.log('Shared Markdown: blind replacement lost 1 contribution; revision check + rebase kept both with 1 retry.');

// Two independent edits to the same value are a deliberately bad representation.
const left = new Y.Doc(), right = new Y.Doc();
left.getText('rule').insert(0,'Keep 7 days.');
Y.applyUpdate(right,Y.encodeStateAsUpdate(left));
for (const [doc,value] of [[left,'14'],[right,'30']]) {
  const text = doc.getText('rule');
  text.delete(5,1);
  text.insert(5,value);
  doc.getMap('ruleFields').set('days',value);
}
Y.applyUpdate(left,Y.encodeStateAsUpdate(right));
Y.applyUpdate(right,Y.encodeStateAsUpdate(left));
const merged = left.getText('rule').toString();
assert.equal(merged, right.getText('rule').toString());
assert.match(merged,/^Keep (1430|3014) days\.$/);
assert.equal(left.getMap('ruleFields').size,1);
console.log('Same field: Y.Text converged to',JSON.stringify(merged),'Y.Map exposed only one value.');
left.destroy(); right.destroy();

const a = replica(createWorkspace, {actor:'writer-a',sources});
const b = replica(createWorkspace, {actor:'writer-b',sources});
const c = replica(createWorkspace, {actor:'reviewer',sources,reader:true,watches:['retention']});
const note = {action:'write',id:'notes/private.md',text:'private-sentinel'};
a.desk(note);
const first = a.publish(proposals[0]);
const second = b.publish(proposals[1]);
assert.throws(() => read(b,first));
assert.throws(() => c.publish(proposals[0]));
assert.throws(() => a.publish({...proposals[0],source:note.id}));
const a1 = a.changes(), b1 = b.changes();
const extra = a.publish({topic:'editing',statement:'Editing requires approval.',source:'access.md'});
const a2 = a.changes(Y.encodeStateVectorFromUpdate(a1));

// Later delta arrives first; duplicate deliveries must not duplicate notices.
for (const update of [a2,b1,b1,a1,a2]) c.receive(update);
for (const update of [a1,a2,a1]) b.receive(update);
a.receive(b1);
const draft = read(a,'draft.md');
assert.deepEqual(read(b,'draft.md'),draft);
assert.deepEqual(read(c,'draft.md'),draft);
assert.deepEqual(draft.references.map(r => r.id).sort(),[first,second,extra].sort());
assert.deepEqual(c.notices().sort(),[first,second].sort());
assert.deepEqual(c.notices(),[]);
assert.deepEqual(a.notices(),[]);
assert.equal(read(c,first).references[0].id,'guide.md');
assert.equal(read(c,second).references[0].id,'notice.md');
assert.deepEqual(c.desk({action:'impact',id:'notice.md'}).links.map(r => r.id),[second,'draft.md']);
assert(c.desk({action:'find',text:'30 days'}).hits.some(hit => hit.id===second));
const conflict = c.compare().find(hint => hint.kind==='different values');
assert.deepEqual(conflict.sites.map(s => s.id).sort(),[first,second].sort());
assert.equal(read(a,note.id).markdown,note.text);
for (const peer of [b,c]) {
  assert.throws(() => read(peer,note.id));
  assert.deepEqual(peer.desk({action:'find',text:note.text}).hits,[]);
}
assert(!Buffer.from(a.changes()).includes(note.text));
const resumed = replica(createWorkspace, {actor:'late reader',sources,reader:true});
resumed.receive(c.changes());
assert.deepEqual(read(resumed,'draft.md'),draft);
assert.deepEqual(resumed.compare(),c.compare());
const checkpoint = a.changes();
console.log('PASS: independent claims, identical linked draft, offline catch-up, duplicate delivery, selective notices, private notes, late reader.');
console.log('Edda flagged the differing values; no decision was auto-approved.');
console.log('Yjs encoded bytes (not model tokens):', {checkpoint:checkpoint.length, additionalFinding:a2.length, alreadySynced:a.changes(b.vector()).length});
for (const p of [a,b,c,resumed]) p.close();
