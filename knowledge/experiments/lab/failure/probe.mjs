import {mkdtempSync,writeFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {resolve,join} from 'node:path';
import {spawnSync} from 'node:child_process';
import {finding,page,source,testFile} from './link.mjs';
export function probe({create,input,check}){
  const tmp=mkdtempSync(join(tmpdir(),'manager-failure-'));
  const env={PATH:process.env.PATH,HOME:process.env.HOME,GOPROXY:'off',GOTOOLCHAIN:'local',GOENV:'off',GOWORK:'off'};
  const lab='knowledge/experiments/lab/';
  const file=(id,text)=>{const path=join(tmp,id);writeFileSync(path,text);return path};
  const run=(args,expected)=>{
    const p=spawnSync('go',['test','-count=1','-mod=readonly',...args],{env,encoding:'utf8',timeout:60000,maxBuffer:2**20});
    if(p.status!==expected)throw Error(`Go status ${p.status}: ${p.error??p.stderr} ${p.stdout.slice(-1400)}`);
    return `exit=${p.status}\n${p.stdout}`;
  };
  try{
    for(const id of ['go.mod',lab+'evidence.mjs',lab+'failure/link.mjs',lab+'failure/probe.mjs','internal/direct/engine_test.go'])input(id);
    const files=Object.fromEntries([page,source,testFile].map(id=>[id,input(id)]));
    const lead=finding(create,files,()=>true);
    check('Authorized direct Edda citation',lead.includes(page+':9')&&lead.includes('128 accepted IDs'));
    for(const id of Object.keys(files))check('No grant for '+id,finding(create,files,p=>p!==id),'');
    check('No citation if claim changed',finding(create,{...files,[page]:files[page].replaceAll('128','256')},()=>true),'');
    check('No direct link',finding(create,{...files,[page]:files[page].replaceAll('retry_window_test.go','unrelated.go')},()=>true),'');
    const original=files[source],changed=original.replace(/(recentIDs\s*=\s*)128/,(_,prefix)=>prefix+'256');
    if(changed===original)throw Error('Retry fixture moved');
    const test=(label,text,json=false)=>{
      const overlay=file(label+'.json',JSON.stringify({Replace:{[resolve(source)]:file(label+'.go',text)}}));
      return run(['-overlay='+overlay,...(json?['-json']:[]),'-run','^TestInboxRetryWindow$','./internal/inbox'],text===changed?1:0);
    };
    const pass=test('pass',original),comment=test('comment',original+'\n// Unrelated edit.\n'),fail=test('fail',changed),structured=test('structured',changed,true);
    check('Real 256-receipt run fails both 128 cases',(fail.match(/--- FAIL: TestInboxRetryWindow\/ack=true\/later=128/g)??[]).length,2);
    env.FEEDBACK_FIXTURE=file('fixture.json',JSON.stringify({lead,pass,comment,fail,structured}));
    const engine='internal/direct/engine.go',line='return observation.render(output, cmd), edit, nil';
    const code=input(engine);
    if(code.split(line).length!==2)throw Error('Recheck shell boundary before running');
    const overlay=file('hook.json',JSON.stringify({Replace:{
      [resolve(engine)]:file('engine.go',code.replace(line,line.replace('observation.render(output, cmd)','labFeedback.render(observation.render(output, cmd))'))),
      [resolve('internal/direct/zz_lab_failure_test.go')]:file('failure_test.go',input(lab+'failure/compound.go.txt')),
      [resolve('internal/direct/zz_lab_hook_test.go')]:file('hook_test.go',input(lab+'failure/hook_test.go.txt')),
    }}));
    const result=run(['-overlay='+overlay,'-run','^TestFeedbackReturnBoundary$','-v','./internal/direct'],0);
    check('GoHand model sees one finding; raw Manager exchange stays unchanged',result.includes('--- PASS: TestFeedbackReturnBoundary'));
  }finally{rmSync(tmp,{recursive:true,force:true})}
}
