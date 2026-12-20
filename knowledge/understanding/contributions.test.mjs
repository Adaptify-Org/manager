import {test} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, rmSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {tmpdir} from 'node:os';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {project, digest} from './layer.mjs';
import {thread, privateReview} from './contributions.mjs';
import {page} from './view.mjs';

const dir = process.env.EDDA_DIR || fileURLToPath(new URL('../../../edda-public/', import.meta.url));
const api = file => pathToFileURL(resolve(dir, 'tools/verification', file));
const {createWorkspace} = await import(api('workspace.js'));
const {openInbox} = await import(api('inbox.js'));
const body = 'Evidence line\nNot yet replicated';
const ref = {source:'trial', revision:digest(body), from:1, to:1};
const note = {id:'ownership', question:'Assigned?', interpretation:'Assigned.', author:'A', limit:'Small trial',
  open:'Can we repeat it?', evidence:[{...ref, role:'observation'}]};

function setup(t) {
  const home = mkdtempSync(join(tmpdir(), 'notebook-test-'));
  t.after(() => rmSync(home, {recursive:true, force:true}));
  const snapshot = (text = body, n = note) => {
    const docs = new Map([['unrelated','PRIVATE'], ['trial', text]]);
    if (text === null) docs.delete('trial');
    const model = project(createWorkspace, [n,{...n,id:'other'}], docs);
    const layer = thread(model, docs);
    const incoming = openInbox(join(home, 'incoming'));
    const kept = openInbox(join(home, 'kept'));
    return {model, layer, inbox:privateReview(layer, incoming, kept), incoming, kept};
  };
  const state = snapshot();
  const {id, base} = state.layer.packet('ownership');
  const proposal = {id, base, kind:'challenge', text:'Private dissent <script>', evidence:[ref]};
  return {...state, proposal, snapshot};
}

test('optional responses survive restart; challenges and replies do not replace the original', async t => {
  const {inbox, proposal, snapshot, model} = setup(t);
  const key = inbox.submit('A', proposal);
  assert.equal(snapshot().inbox.submit('A', proposal), key);
  const reply = {...proposal, kind:'refine', text:'Different reading', replyTo:key};
  assert.throws(() => inbox.submit('B', reply), /current kept/);
  assert.equal(await inbox.keep(key), key);
  assert.equal(await snapshot().inbox.keep(key), key);
  assert.equal(inbox.submit('A', proposal), key);
  const second = inbox.submit('B', reply);
  const rows = snapshot().inbox.list();
  assert.deepEqual(rows.map(c => [c.key,c.state]), [[key,'kept'], [second,'pending']]);
  assert.equal(rows[1].replyTo, key);
  assert.equal(model.notes[0].interpretation, note.interpretation);
  assert.equal(model.find('dissent').length, 0);
  assert.doesNotMatch(page(model), /dissent|Different reading/);
  assert.match(page(model,rows), /Private dissent &lt;script&gt;/);
  assert.doesNotMatch(page(model,rows), /<script>/);
});

test('only scoped evidence, no forged identity, extra fields or cross-question replies', async t => {
  const {layer, inbox, proposal} = setup(t);
  assert.doesNotMatch(JSON.stringify(layer.packet('ownership')), /PRIVATE/);
  for (const changes of [{origin:'impostor'}, {text:'bad\u001b'}, {text:'x'.repeat(4097)}, {kind:'approve'},
    {evidence:[]}, {evidence:[{...ref, to:42}]}, {evidence:[{...ref,revision:'a'.repeat(64)}]},
    {evidence:[{...ref,source:'unrelated',revision:digest('PRIVATE')}]}, {evidence:[{...ref,source:'../secret'}]}]) {
    assert.throws(() => inbox.submit('reader',{...proposal, ...changes}));
  }
  assert.equal(inbox.list().length,0);
  const key = inbox.submit('A',proposal);
  await inbox.keep(key);
  assert.throws(() => inbox.submit('B', {...proposal,id:'other',base:layer.packet('other').base,replyTo:key}), /current kept/);
});

test('source and interpretation drift block stale submissions and keeps without losing pending work', async t => {
  const {proposal, snapshot, inbox} = setup(t);
  const key = inbox.submit('A', proposal);
  for (const state of [snapshot('changed'), snapshot(null), snapshot(body, {...note,interpretation:'Revised'})]) {
    assert.throws(() => state.inbox.submit('B', proposal), /changed/);
    await assert.rejects(state.inbox.keep(key), /changed/);
    const [row] = state.inbox.list();
    assert.equal(row.state, 'pending');
    assert.equal(row.review, true);
    if (row.citations[0].status !== 'matched') assert.equal(row.citations[0].quote, undefined);
  }
});

test('interrupted handoff retries against the same immutable receipt', async t => {
  const {inbox, proposal, incoming, kept} = setup(t);
  const key = inbox.submit('A',proposal);
  kept.hold(incoming.pending()[0].note); // process stopped between write and acknowledgment
  assert.equal(inbox.list().length,1);
  await inbox.keep(key);
  assert.equal(incoming.pending().length,0);
  assert.equal(kept.pending().length,1);
});
