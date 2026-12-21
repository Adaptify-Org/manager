// A single authorized room; peers exchange awareness separately from Y.Doc edits.
import assert from 'node:assert/strict';
import * as Y from 'yjs';
import { Awareness, applyAwarenessUpdate, encodeAwarenessUpdate } from 'y-protocols/awareness';

export const actors = ['Claude', 'Codex'];
export const bulletins = ['standard is now 14 days; Kite is now 30 days.', 'standard is now 14 days; Cedar is now 21 days.'];
export const base = { standard: 7, kite: 7, cedar: 7, archive: 90 };
const target = { standard: 14, kite: 30, cedar: 21, archive: 90 };
const fields = Object.keys(base);
export const arms = ['blind', 'document', 'intent', 'coordinated'];

// Snapshot the same two independent plans in every arm. Share neither the
// private bulletins nor the other writer's model context.
export function presence(arm, plans) {
  assert(arms.includes(arm));
  const docs = actors.map(() => new Y.Doc());
  const peers = docs.map(doc => new Awareness(doc));
  function deliver(i) {
    const source = peers[i];
    const update = encodeAwarenessUpdate(source, [source.clientID]);
    applyAwarenessUpdate(peers[1-i], update, 'peer');
  }
  try {
    if (arm === 'blind') return [null, null];
    for (const [i, peer] of peers.entries()) {
      const state = { actor: actors[i], document: 'retention.md' };
      if (arm !== 'document') {
        state.sections = plans[i].sections;
        state.intent = plans[i].intent;
      }
      peer.setLocalState(state);
      deliver(i);
    }
    const seen = peers.map((peer,i) => peer.getStates().get(peers[1-i].clientID));
    for (const [i, peer] of peers.entries()) {
      peer.setLocalState(null);
      deliver(i);
      assert(!peers[1-i].getStates().has(peer.clientID));
    }
    return seen;
  } finally {
    docs.forEach(doc => doc.destroy());
  }
}

// Each named section is a separate Y.Text. Writers propose changes against
// revision 1. Guarded submission checks each section before accepting a write.
// A stale, different value needs review; don't decide policy by arrival order.
export function score(patches, guarded, order = [0,1]) {
  const seed = new Y.Doc();
  const docs = actors.map(() => new Y.Doc());
  try {
    for (const field of fields) seed.getText(field).insert(0, String(base[field]));
    for (const doc of docs) Y.applyUpdate(doc, Y.encodeStateAsUpdate(seed));
    const submitted = new Map(), revisions = new Map(fields.map(field => [field,1]));
    const duplicates = [], conflicts = [], rejected = [];
    for (const i of order) {
      const seen = new Set();
      for (const {section, days} of patches[i]) {
        assert(fields.includes(section) && Number.isSafeInteger(days) && days > 0);
        assert(!seen.has(section), 'One proposal per writer per section');
        seen.add(section);
        if (submitted.has(section)) {
          (submitted.get(section) === days ? duplicates : conflicts).push(section);
        }
        if (guarded && revisions.get(section) !== 1) {
          rejected.push(section);
          continue;
        }
        submitted.set(section, days);
        revisions.set(section,2);
        const text = docs[i].getText(section);
        docs[i].transact(() => {
          text.delete(0,text.length);
          text.insert(0,String(days));
        });
      }
    }
    const deltas = docs.map(doc => Y.encodeStateAsUpdate(doc,Y.encodeStateVector(seed)));
    for (const [i,doc] of docs.entries()) Y.applyUpdate(doc,deltas[1-i]);
    const read = doc => Object.fromEntries(fields.map(f => [f,doc.getText(f).toString()]));
    const result = read(docs[0]);
    assert.deepEqual(result,read(docs[1]));
    const wrong = fields.filter(f => result[f] !== String(target[f]));
    return { result, duplicates, conflicts, rejected, wrong,
      complete: !wrong.length && !conflicts.length };
  } finally {
    for (const doc of [...docs,seed]) doc.destroy();
  }
}
