import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {digest, project} from './layer.mjs';
import {page, tree} from './view.mjs';

const dir = process.env.EDDA_DIR || fileURLToPath(new URL('../../../edda-public/', import.meta.url));
const {createWorkspace} = await import(pathToFileURL(resolve(dir, 'tools/verification/workspace.js')));
const notes = JSON.parse(readFileSync(new URL('./notes.json', import.meta.url)));
const id = 'experiments/working-context/README.md';
const example = 'Prior line\nPassage about recovery\nA third line';
const citation = {source: 'report', revision: digest(example), from: 2, to: 2, role: 'observation'};
const one = {...notes[0], evidence: [citation]};
const make = (text, n = one) => project(createWorkspace, [n], new Map([['report', text]]));

test('pins the exact selected passage; no evidence by association', () => {
  const p = make(example);
  assert.equal(p.notes[0].review, false);
  assert.equal(p.notes[0].citations[0].quote, 'Passage about recovery');
  assert.deepEqual(p.impacted('missing'), []);
  // A Markdown search lead locates the paragraph, not the pinned citation.
  const hit = p.find('recovery').find(h => h.id === 'report');
  assert.match(hit.passage, /recovery/);
  assert.equal(hit.line, 1);
  assert.doesNotMatch(page(p), /Prior line|A third line/);
});

test('changed or unavailable sources flag only dependent notes on a fresh projection', () => {
  // Use only IDs present in the fixed allowlist in run.mjs, never follow note paths.
  const files = ['decisions/lazy-swarm.md', 'decisions/needs.md', id, 'experiments/partner-intent/README.md',
    'experiments/collaboration/awareness.md', 'experiments/collaboration/commitments.md', 'experiments/collaboration/manager-board.md'];
  const docs = new Map(files.map(f => [f, readFileSync(new URL('../' + f, import.meta.url), 'utf8')]));
  const model = () => project(createWorkspace, notes, docs);
  assert.deepEqual(model().notes.filter(n => n.review), [], 'Review changed research before refreshing a citation');
  for (const status of ['changed', 'unavailable']) {
    if (status === 'changed') docs.set(id, 'Unreviewed replacement'); else docs.delete(id);
    const p = model();
    assert.deepEqual(p.impacted(id), ['continuity','permission']);
    assert.deepEqual(p.notes.filter(n => n.review).map(n => n.id), ['continuity','permission']);
    assert.deepEqual(p.find('diagnosis').find(h => h.id === 'note:permission').review, ['permission']);
    const refs = p.notes.flatMap(n => n.citations).filter(c => c.source === id);
    assert.equal(refs.length, 2);
    assert.ok(refs.every(c => c.status === status && !('quote' in c)));
    assert.doesNotMatch(page(p), /Unreviewed replacement|Codex read the stale note/);
    assert.match(tree(p.notes, 'continuity'), /REVIEW/);
  }
});

test('search is not dependency discovery; text and source links are inert', () => {
  const text = 'Test\n<script>alert(1)</script> [link](elsewhere.md)';
  const p = make(text, {...one, evidence: [{...citation, revision: digest(text)}]});
  assert.deepEqual(p.impacted('elsewhere.md'), []);
  assert.doesNotMatch(page(p), /<script>|href="elsewhere.md"/);
  assert.match(page(p), /&lt;script&gt;/);
  assert.match(page(p), /default-src 'none'/);
});

test('reject malformed notes, invalid ranges, source impersonation and duplicate IDs', () => {
  assert.throws(() => make(example, {...one, evidence: [{...citation, to: 100}]}), /Invalid passage/);
  assert.throws(() => make(example, {...one, evidence: [{...citation, source:'note:continuity'}]}), /Invalid citation/);
  assert.throws(() => make(example, {...one, id: '<script>'}), /Invalid or duplicate/);
  assert.throws(() => project(createWorkspace, [one,one], new Map()), /duplicate/);
});
