// Does a successor need effective queue metadata, or is the latest submission enough?
import {execFileSync} from 'node:child_process';
import {mkdirSync, mkdtempSync, rmSync, writeFileSync} from 'node:fs';
import {join, dirname} from 'node:path';
import {tmpdir} from 'node:os';
import {isDeepStrictEqual} from 'node:util';
import {predict} from '../conditions/predict.mjs';

const revision = '9dbb6d9630aa6f8026ead16b586e625d03772260';
const dir = 'knowledge/experiments/lab/conditions/';
const files = ['board/board.go','board/focus.go','board/needs.go','board/reservation.go',
  'privatejson/read.go','inbox/inbox.go','inbox/read.go','inbox/inbox_test.go'];

function replay(input,hash) {
  const tmp = mkdtempSync(join(tmpdir(),'manager-conditions-'));
  try {
    const env = {PATH:process.env.PATH,HOME:tmp,GOWORK:'off',GOENV:'off',GOPROXY:'off',GOTOOLCHAIN:'local',
      CGO_ENABLED:'0',GIT_NO_REPLACE_OBJECTS:'1',GIT_TERMINAL_PROMPT:'0',GIT_NO_LAZY_FETCH:'1',
      GIT_CONFIG_GLOBAL:'/dev/null',GIT_CONFIG_NOSYSTEM:'1'};
    function run(cmd,args,cwd='.') {
      return execFileSync(cmd,args,{cwd,env,timeout:60000,encoding:'utf8',stdio:['ignore','pipe','pipe']});
    }
    const manifest = {};
    for (const id of files) {
      let text = run('git',['show',`${revision}:internal/${id}`]);
      manifest[id]=hash(text);
      if (id==='inbox/inbox.go') {
        // Wrap two entry points only; Claim still goes through Inspect.
        for (const fn of ['Inspect','Notify']) {
          const head=`func (q *Queue) ${fn}(`;
          if (text.split(head).length !== 2) throw Error(`Missing unique ${fn}`);
          text=text.replace(head,`func (q *Queue) original${fn}(`);
        }
      }
      const path=join(tmp,'internal',id);
      mkdirSync(dirname(path),{recursive:true});
      writeFileSync(path,text);
    }
    if (manifest['inbox/inbox_test.go']!=='5e80591dbd016997d603c74c402cfc3ab5d48161dedfa9c8543e6759e9e6ba22') throw Error('Test suite drift');
    writeFileSync(join(tmp,'go.mod'),'module manager\n\ngo 1.26.0\n');
    writeFileSync(join(tmp,'internal/inbox/observe.go'),input(dir+'observe.go.txt'));
    const output=run('go',['test','-count=1','-v','./internal/inbox'],tmp);
    const tests=[], rows=[];
    let test;
    for (const line of output.split('\n')) {
      if (line.startsWith('=== RUN')) test=line.trim().split(/\s+/).at(-1);
      if (line.startsWith('--- PASS: ')) tests.push(line.split(' ')[2]);
      if (line.startsWith('LAB ')) rows.push({test,...JSON.parse(line.slice(4))});
    }
    return {revision,manifest,go:run('go',['version']).trim(),tests,rows};
  } finally {rmSync(tmp,{recursive:true,force:true});}
}

export default function ({input,hash,check,metric,note}) {
  if (hash(input(dir+'plan.md'))!=='f67864fc77c4fc7d162a28859b5fc4eef9c9371e9da84ddcc430b7384c4f0ced' ||
    hash(input(dir+'predict.mjs'))!=='8a36f7a9a050703f3ee8bf1e07c45ef3b5d561bbc2b2620a15081c70fcf142da') throw Error('Frozen protocol or predictions changed');
  const result = replay(input,hash);
  const {tests,rows} = result;
  check('All original tests passed',tests,['TestBatch','TestFailedUpdate','TestBounds']);
  check('Recorded every expected selector invocation',rows.length,12);
  for (const row of rows) {
    row.latest=predict(row.input,false);
    row.effective=predict(row.input,true);
  }
  const unique=[...new Map(rows.map(r=>[JSON.stringify(r.input),r])).values()];
  const correct=(group,key)=>group.filter(r=>isDeepStrictEqual(r[key],r.actual)).length;
  const missing=rows.flatMap(r=>r.input.entries).filter(e=>!e.submitted).length;
  for (const [label,group] of [['all',rows],['unique',unique]]) {
    metric(label+' observations',group.length);
    for (const key of ['latest','effective']) metric(`${label} ${key} correct`,correct(group,key));
  }
  metric('missing submissions',missing);
  check('No fallback to missing metadata',missing,0);
  check('Effective metadata matches the observed selection',correct(rows,'effective'),rows.length);
  note('Code-informed scripted rules; historical Go tests, not independent LLM decisions. No live inbox.');
  return result;
}
