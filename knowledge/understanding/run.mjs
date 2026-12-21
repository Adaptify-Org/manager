import {readFileSync, lstatSync, mkdirSync} from 'node:fs';
import {resolve, join, isAbsolute} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {project} from './layer.mjs';
import {page, tree} from './view.mjs';
import {thread, privateReview} from './contributions.mjs';

async function input() {
  const chunks = [];
  let length = 0;
  for await (const chunk of process.stdin) {
    length += chunk.length;
    if (length > 16384) throw new Error('Input exceeds 16 KiB');
    chunks.push(chunk);
  }
  return JSON.parse(Buffer.concat(chunks).toString('utf8'));
}

async function notebook(dir, layer) {
  const home = process.env.NOTEBOOK_HOME;
  if (!home || !isAbsolute(home)) throw new Error('Set NOTEBOOK_HOME to a dedicated absolute private directory');
  mkdirSync(home, {recursive:true, mode:0o700});
  const stat = lstatSync(home);
  if (!stat.isDirectory() || stat.uid !== process.getuid() || (stat.mode & 0o077)) throw new Error('Expected an owner-only notebook directory');
  const {openInbox} = await import(pathToFileURL(resolve(dir, 'tools/verification/inbox.js')));
  return privateReview(layer, openInbox(join(home,'incoming')), openInbox(join(home,'kept')));
}

// This host authorizes only this small set of project documents. No path
// from a note, query, Markdown link or Actor reply is opened.
const allowed = [
  'decisions/lazy-swarm.md', 'decisions/needs.md',
  'experiments/working-context/README.md', 'experiments/partner-intent/README.md',
  'experiments/collaboration/awareness.md', 'experiments/collaboration/commitments.md',
  'experiments/collaboration/manager-board.md',
];
const root = fileURLToPath(new URL('../', import.meta.url));
function load(id) {
  let path = root;
  try {
    for (const part of id.split('/')) {
      path = join(path, part);
      if (lstatSync(path).isSymbolicLink()) return;
    }
    const stat = lstatSync(path);
    if (stat.isFile() && stat.size <= 1024 * 1024) return readFileSync(path, 'utf8');
  } catch (e) {
    if (!['ENOENT', 'EACCES', 'ENOTDIR'].includes(e.code)) throw e;
  }
}

async function run([mode = 'tree', ...args]) {
  const dir = process.env.EDDA_DIR || fileURLToPath(new URL('../../../edda-public/', import.meta.url));
  const api = resolve(dir, 'tools/verification/workspace.js');
  const {createWorkspace} = await import(pathToFileURL(api)).catch(e => {
    throw new Error(`Set EDDA_DIR to a trusted Edda checkout with the workspace API: ${e.message}`);
  });
  const notes = JSON.parse(load('understanding/notes.json'));
  const sources = new Map(allowed.map(id => [id, load(id)]).filter(([, text]) => text !== undefined));
  const model = project(createWorkspace, notes, sources);
  const query = args.join(' ').trim();
  const layer = thread(model, sources);
  if (mode === 'packet') return JSON.stringify(layer.packet(query));
  if (['submit','review','private-html','keep'].includes(mode)) {
    const inbox = await notebook(dir, layer);
    if (mode === 'submit') {
      const origin = query === '' ? 'Local contribution' : `Local · ${query}`;
      return inbox.submit(origin, await input());
    }
    if (mode === 'keep') return `Kept privately: ${await inbox.keep(query)}`;
    const items = inbox.list();
    if (mode === 'review') return JSON.stringify(items, null, 2);
    return page(model, items);
  }
  if (mode === 'html' && !query) return page(model);
  if (mode === 'json' && !query) return JSON.stringify(model.notes, null, 2);
  if (mode === 'tree') return tree(model.notes, query);
  if (mode === 'impact' && allowed.includes(query)) {
    const ids = model.impacted(query);
    return tree(model.notes.filter(n => ids.includes(n.id)));
  }
  if (mode === 'find' && query) {
    const hits = model.find(query).slice(0, 6);
    return ['Search leads only · not established relationships', ...hits.map(h =>
      `${h.id}${h.line ? ':'+h.line : ''} → ${h.leads.map(id => h.review.includes(id) ? `${id} (review)` : id).join(', ') || 'no linked notes'}\n  ${h.passage.slice(0,240)}`),
      ...(!hits.length ? ['No matches.'] : [])].join('\n');
  }
  throw new Error('Use tree [note-id], html, json, find QUESTION, impact SOURCE, packet ID, submit [LABEL], review, private-html or keep KEY');
}
try {
  const out = await run(process.argv.slice(2));
  console.log(out.replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g, '�'));
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
