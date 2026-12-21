// A closed synthetic vocabulary for the longitudinal experiment, NOT an
// automatic preference extractor. No user text or assistant output is passed.
import { resolve } from 'node:path';
import { pathToFileURL, fileURLToPath } from 'node:url';
const dir = process.env.EDDA_DIR || fileURLToPath(new URL('../../../../edda/', import.meta.url));
const { createWorkspace } = await import(pathToFileURL(resolve(dir, 'tools/verification/workspace.js')));
const states = {
  concise: 'recommendation first, one key reason',
  brief: 'decision first, one reason, 45 words max',
  evidence: 'measurements first, distinguish hypothesis from fact',
};

// Build Edda records only from corrections already delivered. Preserve the
// earlier events, but point the current preference only at applicable sources.
export function recall(events, scope) {
  const work = createWorkspace();
  const applicable = new Set();
  let current;
  for (const [index, key] of events.entries()) {
    if (!Object.hasOwn(states, key)) throw Error('unknown synthetic correction');
    const id = `feedback-${index + 1}`;
    work.add([{ id, scope: 'incident', paragraphs: [states[key]] }]);
    if (current && (key === 'evidence') !== (current === 'evidence')) applicable.clear();
    applicable.add(id);
    current = key;
  }
  if (!current) return '';
  work.add([{
    id: 'preference', scope: 'incident', revision: events.length,
    paragraphs: [states[current]], references: [...applicable],
  }]);
  const active = work.read('preference', scope);
  if (!active) return '';
  const refs = active.references;
  if (refs.some(r => r.status !== 'present')) throw Error('missing feedback');
  return `Incident feedback x${refs.length}: ${active.paragraphs[0]}`;
}
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  console.log(recall(process.argv.slice(3), process.argv[2]));
}
