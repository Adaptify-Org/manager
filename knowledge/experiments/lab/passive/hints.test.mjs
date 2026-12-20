import {test} from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync,writeFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {pathToFileURL} from 'node:url';
import {resolve} from 'node:path';
import {hints} from './hints.mjs';
import {cases} from './trial.mjs';
const {createWorkspace:create}=await import(pathToFileURL(resolve(process.env.EDDA_DIR||'../edda-public','tools/verification/workspace.js')));
const {files,page}=cases.clock,id='lib/lease.js',output=files[id],result={output,exit:0};
const fresh=(initial=files,allowed=()=>true)=>hints(create,initial,allowed);
test('path is separate; output including whitespace and exit are unchanged, repeat quiet',()=>{
  const decorate=fresh();assert.deepEqual(decorate(result,files),{...result,environment:{related:page}});
  assert.equal(decorate(result,files),result);
  for(const prefix of ['lib/lease.js:1:','1:','     1\t','lib/lease.js:'])assert.equal(fresh()({output:prefix+output.split('\n')[0],exit:0},files).environment.related,page);
});
test('no note on denial, changed source, changed page, failed, empty, ambiguous or capped result',()=>{
  for(const key of [id,page]){
    let grant=true;const decorate=fresh(files,k=>grant||k!==key);grant=false;
    assert.equal(decorate(result,files),result);
    assert.equal(fresh(files,k=>k!==key)(result,files),result);
    assert.equal(fresh()(result,{...files,[key]:'updated'}),result);
  }
  for(const r of [{output,exit:1},{output:'',exit:0},{output:output+'x'.repeat(8192),exit:0}])assert.equal(fresh()(r,files),r);
  const dup={...files,'copy.js':output};assert.equal(fresh(dup)(result,dup),result);
  const shown=fresh();shown({output:files[page],exit:0},files);assert.equal(shown(result,files),result);
});
test('real Bash pipelines, redirects, substitutions and failures keep bytes and status',t=>{
  const cwd=mkdtempSync(join(tmpdir(),'passive-test-'));t.after(()=>rmSync(cwd,{recursive:true,force:true}));
  writeFileSync(join(cwd,'lease.js'),output);
  for(const [cmd,expected,exit] of [['cat lease.js | grep cleanupAfter',output,0],['cat lease.js >file; cmp file lease.js','',0],[`s=$(cat lease.js); printf '%s' "$s"`,output.trimEnd(),0],['cat lease.js; exit 7',output,7]]){
    let r;try{r={output:execFileSync('/bin/bash',['-c',cmd],{cwd,encoding:'utf8'}),exit:0};}catch(e){r={output:e.stdout,exit:e.status};}
    const next=fresh()(r,files);assert.equal(next.output,expected);assert.equal(next.exit,exit);
    assert.equal(!!next.environment,!!expected&&!exit);
  }
});
