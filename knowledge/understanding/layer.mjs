// A projection over one authorized snapshot. No filesystem, provider or Manager API.
import { createHash } from 'node:crypto';

export const digest = text => createHash('sha256').update(text).digest('hex');
const label = value => typeof value === 'string' && value.trim().length > 0;
const check = (condition, message) => { if (!condition) throw new Error(message); };

// A note is an attributed interpretation, not the verdict of an index. Citations
// refer to immutable reviewed versions. Never substitute new wording at old lines.
export function project(createWorkspace, notes, documents) {
  const records = [...documents].map(([id, markdown]) => ({
    id, markdown, revision: digest(markdown), references: [],
  }));
  const sourceID = id => label(id) && !id.startsWith('note:');
  check(records.every(r => sourceID(r.id)), 'Invalid source ID');
  const workspace = createWorkspace(records);
  const byID = new Map();
  for (const note of notes) {
    const {id, question, author, interpretation, limit, open, evidence} = note;
    check(label(id) && /^[a-z][a-z0-9-]*$/.test(id) && !byID.has(id), 'Invalid or duplicate note ID');
    check([question, author, interpretation, limit, open].every(label), `Incomplete note: ${id}`);
    check(Array.isArray(evidence) && evidence.length, `Missing evidence: ${id}`);
    const citations = evidence.map(({source, revision, from, to, role}) => {
      check(sourceID(source) && typeof revision === 'string' && /^[a-f0-9]{64}$/.test(revision)
        && Number.isSafeInteger(from) && Number.isSafeInteger(to) && from > 0 && to >= from
        && ['design', 'observation', 'counterexample', 'limit'].includes(role), `Invalid citation: ${id}`);
      const current = workspace.read(source);
      const citation = {source, revision, from, to, role};
      if (!current) return {...citation, status: 'unavailable'};
      if (current.revision !== revision) return {...citation, status: 'changed', current: current.revision};
      const lines = current.markdown.split(/\r?\n/);
      const quote = lines.slice(from - 1, to).join('\n');
      check(to <= lines.length && label(quote), `Invalid passage: ${id}`);
      return {...citation, status: 'matched', quote};
    });
    byID.set(id, {id, question, author, interpretation, limit, open, citations,
      review: citations.some(c => c.status !== 'matched')});
  }
  // Only deliberate evidence links affect the review list. Neither general
  // Markdown links in the sources nor search results are dependencies.
  workspace.add([...byID.values()].map(n => ({
    id: `note:${n.id}`, revision: digest(JSON.stringify(n)),
    paragraphs: [n.question, n.interpretation, n.limit, n.open],
    references: n.citations.map(c => c.source),
  })));
  const impacted = source => workspace.impact(source)
    .filter(r => r.distance === 1 && r.id.startsWith('note:')).map(r => r.id.slice(5));
  return {
    notes: [...byID.values()],
    impacted,
    find(query) {
      return workspace.find(query).map(({id, line, passage}) => {
        const leads = id.startsWith('note:') ? [id.slice(5)] : impacted(id);
        return {id, line, passage, leads, review: leads.filter(key => byID.get(key).review)};
      });
    },
  };
}
