import {test} from 'node:test';
import assert from 'node:assert/strict';
import {cpSync, existsSync, linkSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';

// A fresh checkout fragment and independent run history for every test.
const project = fileURLToPath(new URL('../../../', import.meta.url));
const dir = 'knowledge/experiments/lab';
function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'manager-lab-'));
  t.after(() => rmSync(root, {recursive:true, force:true}));
  for (const f of ['lab', dir]) cpSync(join(project,f), join(root,f), {recursive:true});
  const write = (path, text) => {
    mkdirSync(join(root,path,'..'), {recursive:true});
    writeFileSync(join(root,path), text);
  };
  const run = (...args) => spawnSync('./lab', args, {cwd:root, encoding:'utf8', timeout:10000,
    env:{PATH:process.env.PATH, EDDA_DIR:resolve(process.env.EDDA_DIR || join(project,'../edda-public'))}});
  function record(name, code=0) {
    const r = run(name, '--json');
    assert.equal(r.status, code, r.stderr + r.stdout);
    const row = JSON.parse(r.stdout);
    assert.deepEqual(JSON.parse(readFileSync(join(root,row.file),'utf8')),row);
    return row;
  }
  return {root, write, run, record};
}

test('starter is runnable, exclusive and path bounded; report never reruns it', t => {
  const {run, record} = fixture(t);
  assert.equal(run('new', '../other').status, 2);
  assert.equal(run('new', 'now').status, 2);
  assert.equal(run('new', 'trial').status, 0);
  assert.equal(run('new', 'trial').status, 2);
  assert.match(run('list').stdout, /trial/);
  const r = record('trial');
  assert.equal(r.metrics.candidate, 1);
  assert.match(run('report').stdout, /PASS  trial/);
  assert.equal(run('history','trial').stdout.trim().split('\n').length,1);
});

test('failed checks and exceptions are retained without advancing state', t => {
  const {run, record, write} = fixture(t);
  const path = `${dir}/cases/probe.mjs`;
  write(path, 'export default ({check}) => { check("ok",true); return 42; }');
  const good = record('probe');
  write(path, 'export default ({check}) => { check("bad",false); return 99; }');
  assert.equal(record('probe',1).state,undefined);
  write(path, 'export default () => { throw Error("interrupted") }');
  assert.equal(record('probe',1).error,'interrupted');
  assert.match(run('report').stdout,/FAIL  probe/);
  write(path, 'export default ({previous,check}) => check("saved",previous,42)');
  const next = record('probe');
  assert.equal(next.previous,good.file);
  assert.deepEqual(next.changed,[path]);
  assert.equal(run('history','probe').stdout.trim().split('\n').length,4);
});

test('return detects changes, disappearance and recovery across processes; demo stays separate', t => {
  const {root, write, record} = fixture(t);
  const actor = 'knowledge/actors/steward.md';
  const code = 'internal/driver/native.go';
  const control = 'internal/direct/history_test.go';
  write(actor, '[code](../../internal/driver/native.go) [report](../experiments/lab/report.md)');
  write(code,'before');
  write(control,'unrelated');
  const first = record('now');
  assert.equal(first.metrics.changes,0);
  write(code,'after');
  write(control,'also changed');
  record('return');
  const second = record('now');
  assert.equal(second.previous,first.file);
  assert.equal(second.metrics.changes,2);
  assert.equal(second.metrics['linked signals'],1);
  write(`${dir}/report.md`,'published');
  assert.equal(record('now').metrics['linked signals'],1);
  assert.equal(record('now').metrics.changes,0);
  rmSync(join(root,code));
  assert.match(record('now').notes.join(' '),/unavailable/);
  write(code,'back');
  assert.match(record('now').notes.join(' '),/appeared/);
  assert.equal(record('now').metrics.changes,0);
});

test('a linked path outside the snapshot cannot add a file; symlink inputs fail closed', t => {
  const {root, write, record} = fixture(t);
  write('knowledge/actors/steward.md','[code](../../internal/driver/native.go) [extra](../../not-approved.md)');
  write('not-approved.md','not an input');
  write('internal/driver/native.go','ok');
  assert.equal(record('now').inputs['not-approved.md'],undefined);
  symlinkSync('../not-approved.md',join(root,'internal/direct-redirect'));
  write(`${dir}/cases/probe.mjs`, 'export default ({input}) => input("internal/direct-redirect")');
  assert.match(record('probe',1).error,/regular project file/);
  rmSync(join(root,'not-approved.md'));
  assert.match(record('probe',1).error,/regular project file/);
});


test('terminal displays public notes without executing controls or advancing the checkpoint', t => {
  const {write, record, run} = fixture(t);
  write('knowledge/actors/steward.md','# Steward\n[driver](../../internal/driver/native.go)');
  write('internal/driver/native.go','before');
  record('now');
  write('internal/driver/native.go','sensitive source text not for display');
  write('knowledge/actors/test-peer.md','# Peer\x1b]0;title\x07');
  write('knowledge/actors/.private.md','# Hidden');
  for (const args of [['view'],['view','--once']]) {
    const r=run(...args);
    assert.equal(r.status,0,r.stderr);
    assert.match(r.stdout,/Peer/);
    assert.match(r.stdout,/Changed +internal\/driver\/native.go/);
    assert.match(r.stdout,/1 recent run\b/);
    assert.doesNotMatch(r.stdout,/Hidden|sensitive source|[\x1b\x07]/);
  }
  assert.equal(record('now').metrics['linked signals'],1);
});

test('terminal distinguishes no Board, unavailable Board and observed claims', async () => {
  const {lines}=await import('./view.mjs');
  const selection=['team','actor','sample','shared'];
  assert.match(lines({},2).join(' '),/No runtime Board selected/);
  assert.match(lines({board:{selection,unavailable:true}},2).join(' '),/Unavailable/);
  const view={claims:[{kind:'claim',scope:'code',actor:'a'}],needs:[{kind:'need',text:'Question?'}]};
  assert.match(lines({board:{selection,view}},2).join(' '),/CLAIMS · 1.*claim · code · a.*Question/);
});

test('read-only lookup follows direct evidence and never records a query or runs tests', t => {
  const {root,write,run}=fixture(t);
  const page='knowledge/understanding/inbox-retries.md';
  write(page,'# Duplicate detection\x1b]0;title\x07\n\nSee [queue](../../internal/inbox/inbox.go) and [other](../../private.md).');
  write('private.md','outside-secret');
  write('internal/inbox/inbox.go','nonpublic implementation');
  const match=run('find','internal/inbox/inbox.go');
  assert.equal(match.status,0,match.stderr);
  assert.match(match.stdout,/Duplicate detection/);
  assert.match(match.stdout,/TestInboxRetryWindow/);
  assert.match(match.stdout,/Evidence unavailable/);
  assert.doesNotMatch(match.stdout,/outside-secret|nonpublic implementation|[\x1b\x07]/);
  assert.match(run('find','duplicate','detection').stdout,/Duplicate detection/);
  assert.match(run('find','private.md').stdout,/No matching/);
  assert.match(run('find','../internal/inbox/inbox.go').stdout,/No matching/);
  assert.equal(run('find').status,2);
  assert.equal(run('new','find').status,2);
  assert.equal(existsSync(join(root,'bin/lab')),false);
});

test('lookup distinguishes an unchecked note, changed inputs and a later failed run', async t => {
  const {root,write,run,record}=fixture(t);
  const {catalog,inputsFor}=await import('./evidence.mjs');
  const entry=catalog.find(e=>e.page.endsWith('/board-replay.md'));
  for(const path of inputsFor(entry)) if(!existsSync(join(root,path))) write(path,'fixture');
  write(entry.page,'# Recovery\n\n[Focus](../../internal/board/focus.go)');
  const lookup=()=>run('find',entry.page).stdout;
  assert.match(lookup(),/No local check/);
  // The fake verification case lives only in this test's temporary project.
  write(`${dir}/cases/verify.mjs`, `export default ({input,check})=>{
    for (const id of ${JSON.stringify(inputsFor(entry))}) input(id);
    check('${entry.page}',input('ok.txt')==='yes');
  }`);
  write('ok.txt','yes');
  record('verify');
  assert.match(lookup(),/Tests passed/);
  write('internal/board/focus.go','different');
  assert.match(lookup(),/Recheck: .*focus.go/);
  write('internal/board/focus.go','fixture');
  write('ok.txt','no');
  record('verify',1);
  assert.match(lookup(),/Last verification did not pass/);
  assert.doesNotMatch(lookup(),/Tests passed/);
});

test('an observation survives ordinary code edits and checks, not a deliberate page correction', async t => {
  const {root,write,run,record}=fixture(t);
  const {catalog,inputsFor}=await import('./evidence.mjs');
  const entry=catalog.find(e=>e.page.endsWith('/board-replay.md'));
  for(const path of inputsFor(entry)) if(!existsSync(join(root,path))) write(path,'fixture');
  const source='internal/board/focus.go';
  const original='# Board recovery\n\nInspect [Focus](../../internal/board/focus.go).';
  write(entry.page,original);
  write(`${dir}/cases/verify.mjs`, `export default ({input,check})=>{
    for (const id of ${JSON.stringify(inputsFor(entry))}) input(id);
    check('${entry.page}',true);
  }`);
  record('verify');
  const lookup=()=>run('find',source).stdout;
  assert.match(lookup(),/Tests passed/);
  const doubt='Do copied claims include archived work?';
  const add=()=>run('observe',entry.page,doubt);
  assert.equal(add().status,0);
  assert.match(add().stdout,/Already present/);
  assert.equal(readFileSync(join(root,entry.page),'utf8'),original+'\n\n> Observation: '+doubt+'\n');
  assert.match(lookup(),/Recheck: .*board-replay.md/);
  assert.match(lookup(),/Unverified observation: Do copied claims/);
  assert.match(run('find','archived work').stdout,/Unverified observation/);
  write(source,'unrelated change');
  record('verify');
  assert.match(lookup(),/Tests passed/);
  assert.match(lookup(),/Unverified observation/);
  assert.equal(run('observe',entry.page,'Are goals distinct?').status,0);
  assert.match(lookup(),/last of 2\): Are goals distinct/);
  write(entry.page,original+'\n\nOnly active claims appear in the snapshot.\n');
  assert.doesNotMatch(lookup(),/Unverified observation/);
  assert.equal(readFileSync(join(root,source),'utf8'),'unrelated change');
});

test('observations cannot create pages or target files outside the selected evidence', t=>{
  const {root,write,run}=fixture(t);
  const id='knowledge/understanding/inbox.md';
  const add=(target,text='A question')=>run('observe',target,text);
  assert.equal(run('new','observe').status,2);
  assert.equal(add(id).status,2);
  assert.equal(existsSync(join(root,id)),false);
  write('private.md','untouched');
  assert.equal(add('private.md').status,2);
  assert.equal(add('../private.md').status,2);
  write(id,'# Inbox');
  for(const bad of ['  ','x'.repeat(321),'line\nRelated: private.md','a\x1bb','[link](../../private.md)','<script>']) {
    assert.equal(add(id,bad).status,2);
  }
  assert.equal(readFileSync(join(root,id),'utf8'),'# Inbox');
  rmSync(join(root,id));
  symlinkSync('../../private.md',join(root,id));
  assert.equal(add(id).status,2);
  rmSync(join(root,id));
  linkSync(join(root,'private.md'),join(root,id));
  assert.equal(add(id).status,2);
  assert.equal(readFileSync(join(root,'private.md'),'utf8'),'untouched');
  assert.equal(existsSync(join(root,'bin/lab')),false);
});

test('one free-text signal needs no classification, never becomes a result or reads a link', t => {
  const {root,run,write}=fixture(t);
  const path='bin/lab/signals.md';
  assert.match(run('signal').stdout,/No local signals/);
  assert.equal(existsSync(join(root,'bin')),false);
  assert.equal(run('new','signal').status,2);
  const line='A root was missing. Why?';
  for (const text of ['','one\ntwo','\x1b[2J']) assert.equal(run('signal',text).status,2);
  assert.equal(run('signal',line).status,0);
  assert.equal(run('signal',line).status,0); // Two observations are not necessarily duplicates.
  assert.equal(readFileSync(join(root,path),'utf8'),line+'\n'+line+'\n');
  assert.equal(run('signal').stdout,line+'\n'+line+'\n');
  assert.match(run('history').stdout,/No recorded runs/);
  assert.doesNotMatch(run('report').stdout,/A root was missing/);
  for (const args of [['view'],['view','--once']]) {
    const out=run(...args);
    assert.equal(out.status,0,out.stderr);
    assert.doesNotMatch(out.stdout,/A root was missing/);
  }
  write('private','private data');
  for (const link of [linkSync,symlinkSync]) {
    rmSync(join(root,path)); link(join(root,'private'),join(root,path));
    assert.equal(run('signal','new').status,2);
    assert.equal(run('signal').status,2);
    assert.equal(readFileSync(join(root,'private'),'utf8'),'private data');
  }
  rmSync(join(root,'bin'),{recursive:true});
  symlinkSync(root,join(root,'bin'));
  assert.equal(run('signal','new').status,2);
  assert.equal(existsSync(join(root,'lab/signals.md')),false);
});
