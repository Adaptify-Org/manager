import {emitKeypressEvents} from 'node:readline';
import {execFile, execFileSync} from 'node:child_process';
import {existsSync, mkdtempSync, readdirSync, realpathSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {promisify} from 'node:util';
import {actor, ids} from './sources.mjs';

const dir = 'knowledge/experiments/lab';
// Only these published Markdown documents have a full-text view. Other inputs
// are represented by file identity; neither links nor prior run data selects a path.
const readable = new Set([actor, `${dir}/report.md`,
  'knowledge/experiments/goldfish/claude-profile-observation.md',
  'knowledge/experiments/goldfish/bash-context-opus-preflight.md']);

export function snapshot({read, hash, history, experiments}) {
  const cases = experiments().map(file => file.slice(0,-4));
  const recent = [];
  const latest = new Map();
  let checkpoint;
  for (const r of history()) {
    if (!cases.includes(r.name)) continue;
    if (!checkpoint && r.name === 'now' && r.ok && r.state?.actor === actor) checkpoint = r;
    if (recent.length < 50 || !latest.has(r.name)) {
      const record = {name:r.name, at:r.at, ms:r.ms, ok:r.ok, total:r.checks.length,
        passed:r.checks.filter(c => c.pass).length, metrics:r.metrics,
        labels:r.checks.map(c => [c.label,c.pass]), notes:r.notes};
      if (recent.length < 50) recent.push(record);
      if (!latest.has(r.name)) latest.set(r.name,record);
    }
    if (recent.length === 50 && latest.size === cases.length && checkpoint) break;
  }
  const documents = {};
  const folder = 'knowledge/actors';
  const actors = [];
  if (existsSync(folder) && realpathSync(folder) === resolve(folder)) {
    for (const f of readdirSync(folder,{withFileTypes:true})) {
      if (!f.isFile() || !/^[a-zA-Z0-9][a-zA-Z0-9_-]*\.md$/.test(f.name) || /^readme\./i.test(f.name)) continue;
      const id = `${folder}/${f.name}`;
      actors.push(id);
      documents[id] = read(id);
    }
  }
  const sources = [actor,...ids].map(id => {
    const old = checkpoint?.state.sources[id];
    const prior = id === actor ? checkpoint?.inputs[actor] : old?.revision;
    let revision;
    try {
      const text = read(id);
      revision = hash(text);
      if (readable.has(id)) documents[id] = text;
    } catch (e) {
      if (e.code !== 'ENOENT') throw e;
    }
    const status = !checkpoint ? 'No baseline' : !revision ? (prior ? 'Unavailable' : 'Not present') :
      !prior ? 'Appeared' : prior === revision ? 'Unchanged' : 'Changed';
    return {id,status,revision:revision?.slice(0,12),distance:old?.distance};
  });
  return {checkpoint:checkpoint?.at, sources, documents, recent, actors,
    cases:cases.map(name => ({name, result:latest.get(name),
      description:read(`${dir}/cases/${name}.mjs`).split('\n')[0].replace(/^\/\/ /,'')}))};
}

// Build the passive helper only on explicit opt-in. All reads recheck grants.
function prepareBoard(selection) {
  if (!selection.length) return () => null;
  const temp = mkdtempSync(join(tmpdir(), 'manager-board-'));
  const helper = join(temp, 'read');
  process.on('exit', () => rmSync(temp,{recursive:true,force:true}));
  execFileSync('go', ['build','-o',helper,`./${dir}/boardview`],
    {env:{...process.env,GOPROXY:'off',GOTOOLCHAIN:'local'},timeout:60000});
  return async () => {
    try {
      const {stdout} = await promisify(execFile)(helper, selection, {timeout:3000,maxBuffer:3<<20});
      return {selection, view:JSON.parse(stdout)};
    } catch { return {selection, unavailable:true}; }
  };
}

const sections = ['Environment','Actors','Board','Lab','Runs'];
// Never let an experiment, note or Board item send terminal control sequences.
const clean = value => String(value).replace(/[\p{Cc}\p{Cf}]/gu,' ');
const stamp = at => at ? at.slice(0,19).replace('T',' ')+' UTC' : 'no record';
const result = r => `${r.ok?'PASS':'FAIL'}  ${r.passed}/${r.total} checks  ${r.ms} ms`;
const plain = text => text.replace(/\[([^\]]+)\]\([^)]+\)/g,'$1').replace(/^#+ /,'');

// A short reading list, not a combined score. Use only notes from the latest
// checked replay. A failed rerun must not surface an older success.
function outcomes(cases) {
  const out = ['WHAT CHANGED?  ·  archived comparisons'];
  for (const [name, title, count] of [
    ['signal-quality','Did more hints improve repairs?',1],
    ['review','Did a second opinion change the answer?',2],
    ['recurrence','Did keeping the chat save money?',2],
  ]) {
    const item = cases.find(c=>c.name===name);
    if (!item) continue;
    const r = item.result;
    out.push(`${title}  ·  ./lab ${name}`);
    if (!r) out.push('  Not replayed here yet.');
    else if (!r.ok) out.push('  Latest replay failed. See Lab for checks.');
    else for (const note of r.notes.slice(0,count)) out.push('  '+note);
  }
  out.push('Small studies. Full cost per verified root is still unknown.');
  return out;
}

export function lines(data, tab = 0) {
  const out = [];
  const {sources, actors, cases, recent, documents, checkpoint, board} = data;
  if (tab === 0) {
    const pending = sources.filter(s => ['Appeared','Changed','Unavailable'].includes(s.status));
    const checks = cases.flatMap(c => c.result?.labels || []);
    if (data.localNote) out.push('Latest local note  ·  ./lab signal', '  '+data.localNote, '');
    out.push(...outcomes(cases), '', `Steward visit  ${stamp(checkpoint)}   |   ${checkpoint ? pending.length+(pending.length===1?' change':' changes') : 'no baseline'}`,
      `Replay checks  ${checks.filter(c=>c[1]).length}/${checks.length} passed · ${cases.length} cases · ${recent.length} recent run${recent.length===1?'':'s'}`,
      `Board  ${!board ? 'not selected' : board.view ? board.selection.join(' / ') : 'unavailable'}`,
      '', 'PUBLISHED INTERESTS');
    for (const id of actors) {
      out.push(plain(documents[id].split('\n')[0]));
      for (const topic of documents[id].split('\n').filter(l=>l.startsWith('## '))) out.push('  - '+plain(topic));
    }
    if (!actors.length) out.push('No published notes.');
    out.push('', 'LATEST LAB RESULTS');
    for (const c of cases) out.push(`${c.name.padEnd(14)} ${c.result ? result(c.result) : 'not run'}`);
    out.push('', 'SOURCES SINCE VISIT');
    for (const s of [...pending,...sources.filter(s=>!pending.includes(s))]) out.push(`${s.status.padEnd(12)} ${s.id}`);
    out.push('', 'SHARED EVIDENCE');
    for (const [id,text] of Object.entries(documents)) if (!actors.includes(id)) out.push('', ...text.split('\n').map(plain));
  } else if (tab === 1) {
    out.push('Published notes, not live processes or private sessions.');
    for (const id of actors) out.push('',id,...documents[id].split('\n').map(plain));
    if (!actors.length) out.push('No published notes.');
  } else if (tab === 2) {
    if (!board) out.push('No runtime Board selected.','./lab view --board TEAM ACTOR PROJECT WORKSPACE', 'Use shared or an existing workspace ID.');
    else {
      out.push(board.selection.join(' / '));
      if (!board.view) out.push('Unavailable. Check the selection and grants.');
      else for (const name of ['goals','claims','reservations','needs','notes']) {
        const marks = board.view[name] || [];
        out.push('',`${name.toUpperCase()} · ${marks.length}`);
        for (const m of marks) {
          out.push([m.state || m.kind,m.scope,m.actor,m.need_id,m.goal_id,m.text].filter(Boolean).join(' · '));
          if (m.holder) out.push(`  Held by ${m.holder.actor}`);
          for (const e of m.evidence || []) out.push(`  ${e.actor}: ${e.text || e.kind}`);
        }
      }
    }
  } else if (tab === 3) {
    out.push(...outcomes(cases), '', 'Saved results. Passing checks do not prove a hypothesis.');
    for (const {name,description,result:r} of cases) {
      out.push('',`${name}  ${r ? result(r)+'  '+stamp(r.at) : 'not run'}`,description);
      if (!r) continue;
      for (const [key,value] of Object.entries(r.metrics)) out.push(`  ${key}: ${value}`);
      for (const [key,pass] of r.labels) if (!pass) out.push(`  FAILED: ${key}`);
      out.push(...r.notes);
    }
  } else {
    for (const r of recent) out.push(`${stamp(r.at)}  ${r.name.padEnd(13)}  ${result(r)}`);
    if (!recent.length) out.push('No runs saved.');
  }
  return out.map(clean);
}

// Keep the interactive display within the terminal even for long paths and wide glyphs.
function wrap(text, width) {
  const rows = [];
  let line = '', size = 0;
  for (const char of text) {
    const n = char.codePointAt(0) > 0x2ff ? 2 : 1;
    if (size+n > width) {rows.push(line); line=''; size=0;}
    line+=char; size+=n;
  }
  return [...rows,line];
}
export async function view(deps, once, selection = []) {
  const board = prepareBoard(selection);
  const read = async () => ({...snapshot(deps),board:await board()});
  const {stdin,stdout} = process;
  if (once || !stdin.isTTY || !stdout.isTTY || process.env.TERM === 'dumb') {
    const data = await read();
    console.log('MANAGER / WORKSPACE · read only');
    console.log(lines(data).join('\n').split('\nSHARED EVIDENCE\n')[0]);
    if (selection.length) console.log(lines(data,2).join('\n'));
    return;
  }
  // Never include local observations in --once, piped output or run files.
  function localNote() {
    try {
      const text = deps.signals?.().at(-1);
      return text?.length > 240 ? text.slice(0,239)+'…' : text;
    } catch { return 'Local notes unavailable.'; }
  }
  let tab=0, offset=0, data, closed=false, busy=false, refreshed='';
  function draw() {
    if (closed) return;
    const width=Math.max(2,stdout.columns-1), height=Math.max(1,stdout.rows-3);
    const body = data ? lines(data,tab).flatMap(s=>wrap(s,width)) : ['No snapshot available. Press r to retry.'];
    offset=Math.max(0,Math.min(offset,body.length-height));
    const names = width<50 ? ['Env','Actors','Board','Lab','Runs'] : sections;
    const tabs = names.map((s,i)=>i===tab ? `[${i+1} ${s}]` : `${i+1} ${s}`).join(width<50?' ':'  ');
    const header = width < 60 ? `MANAGER · read only · ${refreshed}` : `MANAGER  /  ${sections[tab]}  ·  read only  ·  ${refreshed}`;
    const footer = width<60 ? `q quit  r refresh  j/k scroll  Tab next` : `q quit  r refresh  j/k scroll  Tab next  ${offset+1}-${Math.min(offset+height,body.length)}/${body.length}  ·  5s`;
    const screen=[header.slice(0,width),tabs.slice(0,width),...body.slice(offset,offset+height)];
    while (screen.length<height+2) screen.push('');
    stdout.write('\x1b[H\x1b[2J'+screen.join('\r\n')+'\r\n'+footer.slice(0,width));
  }
  async function refresh() {
    if (busy) return;
    busy=true;
    try {data=await read(); data.localNote=localNote(); refreshed='view '+new Date().toLocaleTimeString('en-GB');}
    catch { data=undefined;refreshed='unavailable'; }
    busy=false;draw();
  }
  const timer=setInterval(refresh,5000);
  const raw=stdin.isRaw;
  function close() {
    if (closed) return;
    closed=true;clearInterval(timer);
    stdin.off('keypress',key);stdout.off('resize',draw);
    stdin.setRawMode(raw);stdin.pause();stdout.write('\x1b[?25h\x1b[?1049l');
  }
  function key(ch,k) {
    if (ch==='q'||k.ctrl&&k.name==='c') return close();
    if (ch==='r') return refresh();
    if (/^[1-5]$/.test(ch)) {tab=Number(ch)-1;offset=0;}
    else if (k.name==='tab'||k.name==='right'||k.name==='left') {tab=(tab+(k.name==='left'||k.shift?-1:1)+sections.length)%sections.length;offset=0;}
    else if (k.name==='up'||ch==='k') offset--;
    else if (k.name==='down'||ch==='j') offset++;
    else if (k.name==='pagedown'||k.name==='pageup') offset+=(k.name==='pageup'?-1:1)*Math.max(1,stdout.rows-3);
    else if (k.name==='home'||ch==='g') offset=0;
    else if (k.name==='end'||ch==='G') offset=Infinity;
    draw();
  }
  emitKeypressEvents(stdin);
  for (const sig of ['SIGINT','SIGTERM','SIGHUP','exit']) process.once(sig,close);
  stdin.setRawMode(true); stdin.on('keypress',key); stdin.resume();stdout.on('resize',draw);
  stdout.write('\x1b[?1049h\x1b[?25l');
  await refresh();
}
