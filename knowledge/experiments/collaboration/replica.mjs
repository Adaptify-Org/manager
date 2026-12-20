// One in-memory replica per trusted host, one authorization group per Y.Doc.
// This experiment exchanges updates between known hosts, never model-supplied bytes.
import { randomUUID } from 'node:crypto';
import * as Y from 'yjs';
import { deskForWorkspace } from '../working-context/desk.mjs';

export function replica(createWorkspace, { actor, sources, watches = [], reader = false }) {
  const work = createWorkspace(sources);
  const desk = deskForWorkspace(work);
  const doc = new Y.Doc();
  const findings = doc.getMap('findings');
  const draft = doc.getText('draft');
  const pending = new Set();

  // Each finding has an independent ID. Index the source link, not its body.
  findings.observe((event, transaction) => {
    for (const id of event.keysChanged) {
      const { topic, author, statement, source } = findings.get(id);
      work.add([{ id, markdown: `${statement}\n\n${author} · [Evidence](${source})` }]);
      if (!transaction.local && watches.includes(topic)) pending.add(id);
    }
  });
  draft.observe(() => {
    const page = {id:'draft.md', markdown:draft.toString()};
    if (work.read(page.id)) work.update([page]); else work.add([page]);
  });

  function publish({ topic, statement, source }) {
    if (reader || !['retention','editing'].includes(topic) ||
        typeof statement !== 'string' || !statement.trim() || Buffer.byteLength(statement) > 512 ||
        !sources.some(page => page.id === source)) throw Error('Publication refused');
    const id = `finding-${randomUUID()}.md`;
    doc.transact(() => {
      findings.set(id, { topic, author:actor, statement, source });
      draft.insert(draft.length, `- ${topic}: [${actor}](${id})\n`);
    });
    return id;
  }
  return {
    desk, publish,
    notices() {
      const ids = [...pending];
      pending.clear();
      return ids;
    },
    // Compare only public findings. Private drafts must not leak via discrepancies.
    compare() {
      const records = Array.from(findings.keys(), id => ({id,markdown:work.read(id).markdown}));
      return createWorkspace(records).compare();
    },
    vector: () => Y.encodeStateVector(doc),
    changes: vector => Y.encodeStateAsUpdate(doc, vector),
    receive: bytes => Y.applyUpdate(doc, bytes),
    close: () => doc.destroy(),
  };
}
