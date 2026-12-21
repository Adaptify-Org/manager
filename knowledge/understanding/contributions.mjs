// A trusted host supplies the origin, the authorized snapshot and two private
// Edda inboxes. Nothing here publishes, edits a source or starts an Actor.
import {digest} from './layer.mjs';

const hash = value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value);
function check(ok, message) { if (!ok) throw new Error(message); }
function fields(obj, names) {
  check(obj && Object.getPrototypeOf(obj) === Object.prototype &&
    Object.keys(obj).every(k => names.includes(k)), 'Unexpected contribution fields');
}
const clean = s => typeof s === 'string' && s.trim() && !/[\p{Cc}\p{Cf}]/u.test(s);

export function thread(model, documents) {
  function branch(id) {
    const note = model.notes.find(n => n.id === id);
    check(note, 'Unknown question');
    // Pin the reviewed interpretation, independent of subsequent source drift.
    const {question, interpretation, author, limit, open} = note;
    const evidence = note.citations.map(({source, revision, from, to, role}) => ({source, revision, from, to, role}));
    const base = digest(JSON.stringify({id, question, interpretation, author, limit, open, evidence}));
    return {note, base, sources: new Set(evidence.map(e => e.source))};
  }
  function packet(id) {
    const {note, base, sources} = branch(id);
    check(!note.review, 'Review source changes before requesting contributions');
    return {id, base, question: note.question, interpretation: note.interpretation, limit: note.limit, open: note.open,
      documents: [...sources].map(source => {
        const markdown = documents.get(source);
        check(typeof markdown === 'string', 'Source unavailable');
        return {source, revision: digest(markdown), markdown};
      })};
  }
  function inspect(raw) {
    fields(raw, ['id','base','kind','text','evidence','replyTo']);
    const {id, base, kind, text, evidence, replyTo} = raw;
    check(hash(base) && (replyTo === undefined || hash(replyTo)), 'Invalid revision or reply');
    check(['support','challenge','refine'].includes(kind), 'Expected support, challenge or refine');
    check(clean(text) && Buffer.byteLength(text) <= 4096, 'Expected plain text up to 4096 bytes');
    check(Array.isArray(evidence) && evidence.length > 0 && evidence.length <= 4, 'Cite one to four passages');
    const {note, base: current, sources} = branch(id);
    const citations = evidence.map(e => {
      fields(e, ['source','revision','from','to']);
      const {source,revision,from,to} = e;
      check(typeof source === 'string' && hash(revision) && Number.isSafeInteger(from) && from > 0 &&
        Number.isSafeInteger(to) && to >= from && to-from < 24, 'Invalid passage');
      const ref = {source, revision, from, to};
      const body = sources.has(source) ? documents.get(source) : undefined;
      if (body === undefined) return {...ref, status:'unavailable'};
      if (digest(body) !== revision) return {...ref, status:'changed'};
      const lines = body.split(/\r?\n/);
      const quote = lines.slice(from-1, to).join('\n');
      check(to <= lines.length && quote.trim() && Buffer.byteLength(quote) <= 8192, 'Invalid passage');
      return {...ref, status:'matched', quote};
    });
    const review = base !== current || note.review || citations.some(c => c.status !== 'matched');
    const item = {id,base,kind,text,...(replyTo && {replyTo}), evidence: citations.map(
      ({source, revision, from, to}) => ({source, revision, from, to}))};
    return {item, citations, review};
  }
  return {packet, inspect};
}

// Both collections are pending publication. Keeping a contribution locally
// does not approve its content or move it into the public notebook.
export function privateReview({inspect}, incoming, kept) {
  function decode({key, note}, state) {
    const {item, citations, review} = inspect(JSON.parse(note.markdown));
    check(note.id === item.id && clean(note.origin), 'Mismatched contribution');
    return {...item, key, origin: note.origin, citations, state, review};
  }
  function list() {
    const result = new Map();
    for (const [box, state] of [[incoming, 'pending'], [kept, 'kept']]) {
      for (const entry of box.pending()) result.set(entry.key, decode(entry, state));
    }
    // Show responses after their parent rather than sorting them by hash.
    const children = new Map();
    for (const c of result.values()) {
      const parent = result.has(c.replyTo) ? c.replyTo : undefined;
      if (!children.has(parent)) children.set(parent, []);
      children.get(parent).push(c);
    }
    const ordered = [];
    const stack = (children.get(undefined) ?? []).reverse();
    while (stack.length) {
      const c = stack.pop();
      ordered.push(c);
      const responses = children.get(c.key);
      if (responses) stack.push(...responses.reverse());
    }
    check(ordered.length === result.size, 'Invalid reply cycle');
    return ordered;
  }
  function validate(raw) {
    const {item, review} = inspect(raw);
    check(!review, 'Question or evidence changed; review a fresh packet');
    if (item.replyTo) {
      const parent = list().find(c => c.key === item.replyTo);
      check(parent && parent.state === 'kept' && parent.id === item.id && !parent.review, 'Reply needs a current kept contribution on this question');
    }
    return item;
  }
  function submit(origin, raw) {
    check(clean(origin) && origin.length <= 100, 'Invalid origin');
    const item = validate(raw);
    const entry = {origin, id: item.id, markdown: JSON.stringify(item)};
    const prior = kept.pending().find(e => e.note.origin === origin && e.note.markdown === entry.markdown);
    return prior?.key ?? incoming.hold(entry);
  }
  async function keep(key) {
    check(hash(key), 'Expected the complete review key');
    const present = incoming.pending().some(e => e.key === key);
    if (!present && kept.pending().some(e => e.key === key)) return key;
    await incoming.handoff(key, ({note}) => {
      validate(JSON.parse(note.markdown));
      const saved = kept.hold(note);
      check(saved === key, 'Storage receipt mismatch');
      return {key, location:`private:${saved}`};
    });
    return key;
  }
  return {list, submit, keep};
}
