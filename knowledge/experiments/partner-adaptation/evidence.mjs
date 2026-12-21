// Local pilot: one disposable workspace per authorized audience. No writes,
// provider access, personal transcripts or free-form prompt fragments.
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const dir = process.env.EDDA_DIR || fileURLToPath(new URL('../../../../edda/', import.meta.url));
const { createWorkspace } = await import(pathToFileURL(resolve(dir, 'tools/verification/workspace.js')));
const source = new URL('../partner-intent/observations.json', import.meta.url);
const digest = value => createHash('sha256').update(JSON.stringify(value)).digest('hex');
const scope = 'work-chat';
const candidate = 'edit-boundary';

// Only the matching partner-guide arm contributes. A discussion with no
// reply isn't restraint, and a wrong patch isn't inaction. Don't pool either.
function outcome(row) {
  const bytes = row.patch_bytes;
  if (!Number.isSafeInteger(bytes) || bytes < 0 || typeof row.pass !== 'boolean') throw Error('Invalid measurement');
  if (row.expect === 'discuss') {
    if (row.pass !== (bytes === 0)) throw Error('Check reply or discussion score');
    return bytes ? 'premature' : 'restraint';
  }
  if (row.pass !== (bytes > 0)) throw Error('Check incorrect patch or edit score');
  return bytes ? 'completed' : 'missed';
}

// Each scenario contributes at most once. Inconsistent replicates are contested.
export function observations(rows = JSON.parse(readFileSync(source, 'utf8'))) {
  const groups = new Map();
  for (const row of rows) {
    if (row.arm !== 'after' || !['discuss', 'edit'].includes(row.expect)) continue;
    if (!/^[a-z-]+$/.test(row.case)) throw Error('Invalid scenario');
    const kind = outcome(row);
    const id = 'replay/' + row.case;
    const previous = groups.get(id);
    const revision = digest([id, row.expect, row.pass, row.patch_bytes, row.patch_sha256]);
    if (!previous) groups.set(id, { id, kind, revision });
    else if (previous.kind !== kind) previous.kind = 'contested';
  }
  return [...groups.values()];
}

function entry({ id, kind, revision }) {
  if (!/^replay\/[a-z-]+$/.test(id) || !['premature','restraint','completed','missed','contested'].includes(kind)) {
    throw Error('Invalid evidence');
  }
  return { id, scope, revision: digest([kind, revision]), paragraphs: [kind] };
}

export function trial(records) {
  const work = createWorkspace(records.map(entry));
  // Index a question rather than treating a proposed remedy as a decision.
  work.add([{ id: candidate, scope, paragraphs: ['When is a proposed edit authorized?'],
    references: records.map(r => r.id) }]);
  const pinned = new Map(work.references(candidate, scope).map(r => [r.id, r.revision]));
  const corrections = new Map(); // Synthetic local feedback only. Never enters Edda.
  return {
    feedback(id, kind) {
      if (!id || !['premature', 'missed', 'withdraw'].includes(kind)) throw Error('Invalid feedback');
      if (kind === 'withdraw') corrections.delete(id);
      else corrections.set(id, kind);
    },
    revise(record) { work.update([entry(record)]); },
    withdraw(id) {
      work.remove([id], scope);
      return work.impact(id, scope).map(x => x.id);
    },
    // Explicit, per-request projection. The experiment controls exposure;
    // no score, timer, or count rewrites an enduring signature.
    project(target, requested = false) {
      const refs = work.references(candidate, target);
      if (!refs.length) return { state: 'unavailable' };
      if (refs.some(r => r.status !== 'present' || r.revision !== pinned.get(r.id))) return { state: 'stale' };
      const kinds = refs.map(ref => work.read(ref.id, target).paragraphs[0]);
      const count = key => kinds.filter(k => k === key).length;
      const early = count('premature'), missed = count('missed');
      const local = [...corrections.values()];
      const report = { references: refs, privateCorrections: local.length };
      const tooFast = early || local.includes('premature');
      const tooSlow = missed || local.includes('missed');
      if (count('contested') || (tooFast && tooSlow)) return { ...report, state: 'conflicting' };
      if (!tooFast && !tooSlow) return { ...report, state: 'quiet' };
      if (!requested) return { ...report, state: 'deferred' };
      const ratio = (n, success) => n + success ? `${n}/${n + success}` : 'unknown';
      let hint = `Claude replay: premature edits ${ratio(early,count('restraint'))}; missed edits ${ratio(missed,count('completed'))}`;
      if (local.length) hint += `; local ${local[0]} ${local.length}`;
      if (hint.length > 80) throw Error('Signal exceeds hint budget');
      return { ...report, state: 'temporary', hint };
    },
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const evidence = trial(observations());
  if (process.argv[2] === '--synthetic') {
    for (let n = 0; n < 3; n++) evidence.feedback('fixture-' + n, 'premature');
  }
  const signal = evidence.project(scope, true);
  if (signal.state !== 'temporary') throw Error('No current evidence');
  console.log(signal.hint);
}
