import {signals} from './signal.mjs';
import {createHash, randomUUID} from 'node:crypto';
import {existsSync, lstatSync, mkdirSync, readFileSync, readdirSync, realpathSync, renameSync, writeFileSync} from 'node:fs';
import {resolve, relative} from 'node:path';
import {pathToFileURL} from 'node:url';
import {isDeepStrictEqual} from 'node:util';

const dir = 'knowledge/experiments/lab';
const cases = `${dir}/cases`;
const output = 'bin/lab';
const hash = text => createHash('sha256').update(text).digest('hex');
const valid = name => typeof name === 'string' && /^[a-z][a-z0-9-]{0,47}$/.test(name);
const reserved = ['new', 'list', 'history', 'help', 'report', 'view', 'find', 'observe', 'signal'];
const help = `./lab                   run the offline return experiment
./lab find QUESTION      look up evidence by question or source path, read only
./lab signal [TEXT]     read local notes or append one line in this checkout
./lab observe PAGE TEXT  append a project-visible observation to a shared note
./lab now               check for changes since the last successful Steward visit
./lab view              terminal workspace · --once for a plain snapshot
./lab view --board TEAM ACTOR PROJECT WORKSPACE    include a passive Board
./lab list              show experiments without running them
./lab report            show the latest result for each experiment
./lab NAME              run one trusted experiment
./lab new NAME          create one editable starter, never overwrite
./lab history [NAME]    recent results, newest first
Append --json to a run for its full record.`;
const starter = `// Replace this example with one question and a comparison.
export default function ({check, metric}) {
  const baseline = ['build started'];
  const candidate = [...baseline, 'final error'];
  for (const [name, lines] of Object.entries({baseline, candidate})) {
    metric(name, Number(lines.includes('final error')));
  }
  check('Final diagnostic visible', candidate.at(-1), 'final error');
}
`;

// Read explicitly chosen project inputs only. Never resolve a reference from a note.
function read(id) {
  if (!id || relative('.', resolve(id)) !== id || id.startsWith('..') || lstatSync(id).isSymbolicLink() || realpathSync(id) !== resolve(id)) {
    throw Error(`Use a regular project file, not a link: ${id}`);
  }
  const st = lstatSync(id);
  if (!st.isFile() || st.size > 1024 * 1024) throw Error(`Expected a file up to 1 MiB: ${id}`);
  return readFileSync(id, 'utf8');
}
function* history(name) {
  if (!existsSync(output)) return;
  if (realpathSync(output) !== resolve(output)) throw Error('Refusing linked results directory');
  for (const f of readdirSync(output).sort().reverse()) {
    if (!/^[0-9TZ.-]+-[a-f0-9]{8}\.[a-z][a-z0-9-]*\.json$/.test(f)) continue;
    if (name && !f.endsWith(`.${name}.json`)) continue;
    yield JSON.parse(read(`${output}/${f}`));
  }
}
function latest(name, successful = false) {
  for (const r of history(name)) if (!successful || r.ok) return r;
}
function experiments() {
  return readdirSync(cases).filter(f => f.endsWith('.mjs') && valid(f.slice(0,-4))).sort();
}
function summary(r) {
  return `${r.ok ? 'PASS' : 'FAIL'}  ${r.name}  ${r.checks.filter(c => c.pass).length}/${r.checks.length} checks  ${r.ms} ms`;
}
function eddaLibrary() {
  const lib = resolve(process.env.EDDA_DIR || '../edda-public', 'tools/verification');
  if (!existsSync(`${lib}/workspace.js`)) throw Error('Set EDDA_DIR to a trusted Edda checkout with tools/verification/workspace.js');
  return lib;
}
async function run(name, json) {
  const file = `${cases}/${name}.mjs`;
  if (!existsSync(file)) throw Error(`Unknown experiment: ${name}. Try ./lab list`);
  const previous = latest(name, true);
  const started = performance.now();
  const r = {name, at: new Date().toISOString(), node: process.version, inputs: {}, checks: [], metrics: {}, notes: []};
  const cache = new Map();
  function input(id) {
    if (!cache.has(id)) {
      const text = read(id);
      cache.set(id, text);
      r.inputs[id] = hash(text);
    }
    return cache.get(id);
  }
  const ctx = {
    input, hash, previous: previous?.state,
    note: text => r.notes.push(text),
    metric(key, value) {
      if (!Number.isFinite(value)) throw Error(`Not a finite metric: ${key}`);
      r.metrics[key] = value;
    },
    check(label, actual, expected = true) {
      r.checks.push({label, pass: isDeepStrictEqual(actual, expected), actual, expected});
    },
    async edda() {
      const lib = eddaLibrary();
      const modules = ['workspace', 'compare-wording', 'markdown-core', 'search-core', 'wording-core'];
      r.edda = hash(JSON.stringify(modules.map(m => hash(readFileSync(`${lib}/${m}.js`)))));
      return (await import(pathToFileURL(`${lib}/workspace.js`))).createWorkspace;
    },
  };
  try {
    input(file);
    input(`${dir}/run.mjs`);
    const experiment = await import(pathToFileURL(resolve(file)));
    r.state = await experiment.default(ctx);
    if (!r.checks.length) throw Error('Experiment did not check any outcomes');
    r.ok = r.checks.every(c => c.pass);
  } catch (e) {
    r.ok = false;
    r.error = e.message ?? String(e);
  }
  if (!r.ok) delete r.state;
  r.ms = Math.round(performance.now() - started);
  if (previous) {
    r.previous = previous.file;
    r.changed = [...new Set([...Object.keys(previous.inputs), ...Object.keys(r.inputs)])]
      .filter(id => previous.inputs[id] !== r.inputs[id]);
    if (r.edda !== previous.edda) r.changed.push('Edda library');
  }
  mkdirSync(output, {recursive:true, mode:0o700});
  if (realpathSync(output) !== resolve(output)) throw Error('Refusing linked results directory');
  r.file = `${output}/${r.at.replaceAll(':', '-')}-${randomUUID().slice(0,8)}.${name}.json`;
  const record = JSON.stringify(r, null, 2) + '\n';
  if (Buffer.byteLength(record) > 1024*1024) throw Error('Keep result records under 1 MiB');
  writeFileSync(r.file + '.tmp', record, {flag:'wx', mode:0o600});
  renameSync(r.file + '.tmp', r.file);
  if (json) process.stdout.write(record);
  else {
    console.log(summary(r));
    for (const note of r.notes) console.log(`  ${note}`);
    for (const [key, value] of Object.entries(r.metrics)) {
      const old = previous?.metrics[key];
      console.log(`  ${key}: ${old != null && old !== value ? `${old} → ` : ''}${value}`);
    }
    for (const c of r.checks.filter(c => !c.pass)) console.error(`  ${c.label}: expected ${JSON.stringify(c.expected)}, got ${JSON.stringify(c.actual)}`);
    if (r.error) console.error(`  ${r.error}`);
    if (r.changed?.length) console.log(`  Changed inputs: ${r.changed.join(', ')}`);
    console.log(`  ${r.file}`);
  }
  if (!r.ok) process.exitCode = 1;
}

async function main(args) {
  if (args[0] === 'signal') {
    if (args.length > 2) throw Error('Usage: ./lab signal "one line"');
    console.log(args.length === 2 ? signals(args[1]) : signals().join('\n') || 'No local signals yet.');
    return;
  }
  if (args[0] === 'observe') {
    if (args.length!==3) throw Error('Usage: ./lab observe knowledge/understanding/NAME.md "short public observation"');
    const {observe}=await import('./observation.mjs');
    console.log(observe({read,page:args[1],text:args[2]}));
    return;
  }
  if (args[0] === 'find') {
    const query=args.slice(1).join(' ').trim();
    if (!query || query.length>512 || /[\p{Cc}\p{Cf}]/u.test(query)) throw Error('Use a question or source path of 1–512 printable characters');
    const {lookup}=await import('./evidence.mjs');
    const {createWorkspace:create}=await import(pathToFileURL(`${eddaLibrary()}/workspace.js`));
    console.log(lookup({create,read,hash,last:latest('verify'),query}));
    return;
  }
  const json = args.at(-1) === '--json';
  if (json) args.pop();
  const [cmd = 'return', name] = args;
  if (cmd === 'view' && !json) {
    const options = args.slice(1);
    const once = options.at(-1) === '--once';
    if (once) options.pop();
    if (options.length && (options.length !== 5 || options[0] !== '--board' ||
      !options.slice(1,4).every(s => /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$/.test(s)) ||
      !/^(?:shared|[a-f0-9]{64})$/.test(options[4]))) throw Error(help);
    const {view} = await import('./view.mjs');
    return view({read, hash, history, experiments, signals}, once, options.slice(1));
  }
  if (name === '' || json && (reserved.includes(cmd) || cmd === '--help')) throw Error(help);
  if (args.length > 2 || (name && !valid(name)) || (args.length === 2 && !['history','new'].includes(cmd))) throw Error(help);
  if (cmd === 'help' || cmd === '--help') return console.log(help);
  if (cmd === 'list' || cmd === 'report') {
    for (const f of experiments()) {
      const id = f.slice(0,-4);
      if (cmd === 'list') console.log(id.padEnd(14), read(`${cases}/${f}`).split('\n')[0].replace(/^\/\/ /,''));
      else {
        const r = latest(id);
        if (!r) { console.log(`NOT RUN  ${id}`); continue; }
        console.log(summary(r), r.at);
        for (const note of r.notes) console.log(`  ${note}`);
        console.log('  ' + Object.entries(r.metrics).map(([k,v]) => `${k}: ${v}`).join(' · '));
        if (r.error) console.log('  ' + r.error);
      }
    }
    return;
  }
  if (cmd === 'history') {
    const rows = [];
    for (const r of history(name)) { rows.push(r); if (rows.length === 10) break; }
    if (!rows.length) console.log('No recorded runs yet.');
    for (const r of rows) console.log(r.at, summary(r), r.file);
    return;
  }
  if (cmd === 'new') {
    if (!valid(name) || reserved.includes(name)) throw Error('Choose a lowercase name, e.g. ./lab new attention');
    const file = `${cases}/${name}.mjs`;
    writeFileSync(file, starter, {flag:'wx'});
    return console.log(`Edit ${file}, then run ./lab ${name}`);
  }
  if (!valid(cmd)) throw Error(help);
  await run(cmd, json);
}
main(process.argv.slice(2)).catch(e => { console.error(e.message); process.exitCode = 2; });
