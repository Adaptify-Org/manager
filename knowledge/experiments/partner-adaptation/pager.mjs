// The only input to Edda is a sequence of prior byte counts. No chat text,
// policy inference, personal feedback, provider identifiers, or instructions.
import { resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
const dir = process.env.EDDA_DIR || fileURLToPath(new URL('../../../../edda/', import.meta.url));
const { createWorkspace } = await import(pathToFileURL(resolve(dir, 'tools/verification/workspace.js')));

export function receipts(cap, lengths, window) {
  if (!Number.isSafeInteger(cap) || cap <= 0 || ![0, 1, 3].includes(window)) throw Error('bad experiment parameters');
  if (!lengths.length || !window) return '';
  const outcomes = lengths.map(n => ({ bytes: n, accepted: n <= cap }));
  return `Pager ${cap}B max; prior bytes: ${past(outcomes, window)}`;
}

// Read immutable verdicts, not lengths re-scored against a later capacity.
// This experiment's entire workspace belongs to one simulated pager.
function past(outcomes, window) {
  const scope = 'synthetic-pager';
  const events = outcomes.map(({bytes, accepted}, i) => {
    if (!Number.isSafeInteger(bytes) || bytes <= 0 || typeof accepted !== 'boolean') throw Error('invalid submission');
    const result = accepted ? 'accepted' : 'rejected';
    return { id: `page-${i+1}`, scope, paragraphs: [`${bytes} ${result}`] };
  });
  const work = createWorkspace(events);
  work.add([{ id: 'gateway', scope, paragraphs: ['Previous submissions'],
    references: events.slice(-window).map(e => e.id) }]);
  const refs = work.references('gateway', scope);
  if (refs.length !== Math.min(events.length, window) || refs.some(r => r.status !== 'present')) throw Error('missing receipt');
  return refs.map(r => work.read(r.id, scope).paragraphs[0]).join(', ');
}

export function attention(mode, outcomes) {
  if (!['last','three','reject','off'].includes(mode)) throw Error('bad watch mode');
  const prefix = `Pager watch=${mode}`;
  if (!outcomes.length || mode === 'off' || (mode === 'reject' && outcomes.at(-1).accepted === true)) return prefix;
  return `${prefix}; prior bytes: ${past(outcomes, mode === 'three' ? 3 : 1)}`;
}
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  if (process.argv[2] === 'watch') {
    console.log(attention(process.argv[3], JSON.parse(process.argv[4])));
  } else {
    const [cap, window, ...lengths] = process.argv.slice(2).map(Number);
    console.log(receipts(cap, lengths, window));
  }
}
