// With --live only: two concurrent native CLI writers and one fresh reader.
// All prompts and shared evidence in this fixture are synthetic.
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { replica } from './replica.mjs';

const [edda, mode, extra] = process.argv.slice(2);
assert(edda && (!mode || mode === '--live') && !extra, 'Usage: node handoff.mjs EDDA_DIR [--live]');
const live = mode === '--live';
const module = resolve(edda, 'tools/verification/workspace.js');
const { createWorkspace } = await import(pathToFileURL(module));
const sources = [
  { id: 'guide.md', revision: 4, markdown: 'All offline reports expire after 14 days by default. A signed project notice supersedes this default only for that project.' },
  { id: 'kite.md', revision: 7, markdown: 'Signed project notice for Kite: offline reports expire after 30 days. This exception is not available in other projects.' },
];
const names = ['Claude', 'Codex'];
const dir = mkdtempSync(join(tmpdir(), 'manager-handoff-'));
const claude = ['-p', '--model', 'sonnet', '--tools', '', '--strict-mcp-config', '--no-session-persistence', '--setting-sources', ''];
const peers = names.map((actor, i) => replica(createWorkspace, { actor, sources: [sources[i]] }));
const reader = replica(createWorkspace, { actor: 'reviewer', sources, reader: true, watches: ['retention'] });

function ask(cli, flags, prompt) {
  assert(live);
  return new Promise((ok, fail) => {
    const child = execFile(cli, flags, { cwd: dir, timeout: 90000, maxBuffer: 2 << 20 }, (err, stdout) => {
      if (err) fail(Error(`${cli} failed (${err.code ?? err.signal})`));
      else ok(stdout);
    });
    child.stdin.on('error', fail);
    child.stdin.end(prompt);
  });
}

async function collect() {
  if (!live) return [
    { days: 14, quote: 'All offline reports expire after 14 days by default.' },
    { days: 30, quote: 'Signed project notice for Kite: offline reports expire after 30 days.' },
  ];
  const question = source => 'Use only the following synthetic policy excerpt, no tools. Extract its retention duration as an integer number of days, with an exact quote of the complete sentence stating the duration.\n' + source.markdown;
  const schema = JSON.stringify({
    type: 'object', properties: { days: { type: 'integer' }, quote: { type: 'string' } },
    required: ['days', 'quote'], additionalProperties: false,
  });
  writeFileSync(join(dir, 'shape.json'), schema);
  const results = await Promise.allSettled([
    ask('claude', [...claude, '--output-format', 'json', '--json-schema', schema], question(sources[0])),
    ask('codex', ['exec', '--ephemeral', '--ignore-user-config', '--skip-git-repo-check', '--sandbox', 'read-only',
      '--output-schema', 'shape.json', '-o', 'writer.json', '-'], question(sources[1])),
  ]);
  for (const result of results) if (result.status === 'rejected') throw result.reason;
  return [JSON.parse(results[0].value).structured_output, JSON.parse(readFileSync(join(dir, 'writer.json')))];
}

async function review(records) {
  const snapshot = join(dir, 'merged.json');
  writeFileSync(snapshot, JSON.stringify(records));
  const desk = fileURLToPath(new URL('../working-context/desk.mjs', import.meta.url));
  const config = { mcpServers: { lab: { command: process.execPath, args: [desk, 'reader', module, snapshot] } } };
  const path = join(dir, 'lab.json');
  writeFileSync(path, JSON.stringify(config));
  const output = await ask('claude', [...claude, '--mcp-config', path, '--allowedTools', 'mcp__lab__desk',
    '--output-format', 'stream-json', '--verbose'],
  'Review this synthetic collaboration. Use the lab desk, start with draft.md. Two writers disagree on retention. How many days are offline reports retained for Kite and for an unrelated project without a notice? Check the sources and cite filenames and revisions. Use two sentences.');
  for (const line of output.trim().split('\n')) {
    const event = JSON.parse(line);
    if (event.type === 'assistant') for (const c of event.message.content) {
      if (c.type === 'tool_use') console.log('Reader requested:', c.input.action, c.input.id ?? '');
    }
    if (event.type === 'result') {
      assert(!event.is_error && event.result);
      console.log('Review (check manually):', event.result);
      return;
    }
  }
  throw Error('Missing reviewer response');
}

try {
  const outputs = await collect();
  for (const [i, { days, quote }] of outputs.entries()) {
    const { id, markdown } = sources[i];
    assert(Number.isSafeInteger(days) && typeof quote === 'string' && markdown.includes(quote) && quote.includes(`${days} days`));
    console.log(live ? 'Live' : 'Fixture', names[i], quote);
    peers[i].publish({ topic: 'retention', source: id, statement: `Keep offline reports for ${days} days.` });
  }
  for (const peer of peers.slice().reverse()) reader.receive(peer.changes());
  const ids = reader.notices();
  assert.equal(ids.length, 2);
  assert(reader.compare().some(hint => hint.kind === 'different values'));
  const records = ['draft.md', ...ids, ...sources.map(s => s.id)].map(id => {
    const { markdown, revision } = reader.desk({ action: 'read', id }).page;
    return { id, markdown, revision };
  });
  for (const id of ids) {
    const page = reader.desk({ action: 'read', id }).page;
    const [reference] = page.references;
    const source = sources.find(s => s.id === reference.id);
    assert.equal(reference.revision, source.revision);
    assert(page.markdown.includes(source.markdown.match(/\d+ days/)[0]));
  }
  console.log('PASS: merged 2 cited claims, detected different values, resolved both source revisions.');
  if (live) await review(records);
} finally {
  for (const peer of [...peers, reader]) peer.close();
  rmSync(dir, { recursive: true, force: true });
}
