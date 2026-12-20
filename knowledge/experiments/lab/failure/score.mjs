import {execFileSync} from 'node:child_process';
import {mkdtempSync,writeFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {isDeepStrictEqual as same} from 'node:util';
import {finding,page,source,testFile} from './link.mjs';
import {fixture,tool,image,cases} from './trial.mjs';
const dir='knowledge/experiments/lab/';
const sum=(list,fn)=>list.reduce((v,r)=>v+fn(r),0);
const money=x=>Number(x.toFixed(7));
// Only compile the trusted renderer. Never execute commands in records or
// compile the Actor's edits. Feed archived shell strings as JSON on stdin.
function compile(tmp,read,version){
  const env={PATH:process.env.PATH,HOME:process.env.HOME,GOPROXY:'off',GOTOOLCHAIN:'local',GOENV:'off',GOWORK:'off'};
  writeFileSync(join(tmp,'result.go'),read(version+'.go.txt').replace('package direct','package main'));
  writeFileSync(join(tmp,'main.go'),read('render.go.txt'));
  const bin=join(tmp,version);
  execFileSync('go',['build','-o',bin,'main.go','result.go'],{cwd:tmp,env,timeout:30000});
  return (raw,citation,available)=>JSON.parse(execFileSync(bin,[],{input:JSON.stringify({raw,citation,available}),env,timeout:3000,encoding:'utf8'}));
}
export function score({input,hash,check,metric,create}){
  const read=id=>input(dir+'failure/'+id);
  const json=id=>JSON.parse(read(id+'.json'));
  const digest=files=>Object.fromEntries(Object.entries(files).map(([id,v])=>[id,hash(v)]));
  const base=hash(input(dir+'tidy/base.txt').trim());
  check('Same base',base,'582d7f33091656049f680a9910a89fb6fa4c35b55c55281032665e5e12091182');
  for(const [id,digest] of Object.entries({
    'plan.md':'7ec8c72bbec4abfee84582321abb35bdd1e48b4fc13550aededfdddd1e436ddb',
    'trial.mjs':'1eea9f99358d107f51d9b8f01f807c92b0b98a8a24da169ef408c5dbe76af75a',
    'link.mjs':'ddd3eaaa4297a22131c54529bab94f5f0c19d1131af0b71f4087859c6d564c09',
    'result.go.txt':'bf601cfbdbe9cb6dfe51e03e0fa6ba26b0b308bbb6f5503dd45a39bbba226f59',
    'render.go.txt':'d6bb40b403105712ec28130955f3548cfa5866b43921cc8c0b24ce8fa74a5e4b',
    'compound.go.txt':'a63fb2af5615ffa1a21f9cd3726ff1b85106428ec036fd120dc65e8cb1a24cc1',
    'followup.md':'c0f9e1ec053913b12ead416282e5703b5ed20681d864a882dbe36ab94058942e',
  }))check('Frozen '+id,hash(read(id)),digest);
  read('score.mjs');
  const missing=json('compound/uncertain-A.missing');
  check('One unarchived follow-up control; no retry',missing.arm==='A'&&missing.topic==='uncertain'&&!missing.retry&&missing.status.startsWith('not archived'));
  const tmp=mkdtempSync(join(tmpdir(),'manager-returns-'));
  try{
    const render={records:compile(tmp,read,'result'),compound:compile(tmp,read,'compound')};
    const rows=[];
    for(const run of ['records','compound'])for(const [topic,f] of Object.entries(cases))for(const arm of f.order){
      if(run==='compound'&&arm==='A'&&topic==='uncertain')continue;
      const id=`${run}/${topic}-${arm}`,r=json(id),initial=fixture(input,topic),files={...initial};
      const lead=finding(create,initial,()=>true);
      check(id+' initial files, shell and grants',r.topic===topic&&r.arm===arm&&r.status==='success'&&r.exit===0&&r.model==='claude-opus-5-5'&&
        r.image===image&&same(r.tools,['mcp__project__'+tool.name])&&r.task===hash(f.task)&&r.system===base&&same(r.start,digest(initial))&&r.turns<=16);
      const first=r.calls[0].raw;
      check(id+' preflight vs observed first call',r.pre.startsWith(topic==='green'?'exit=0':'exit=1')&&first.startsWith('exit=0\n')&&
        first.includes('--- FAIL: TestInboxRetryWindow (')===(topic!=='green'));
      let sent=false;
      for(const [i,c] of r.calls.entries()){
        Object.assign(files,c.edits);
        const allowed=[page,source,testFile].every(k=>files[k]===initial[k]);
        const actual=arm==='H'&&!sent&&Buffer.byteLength(c.raw)<16384?render[run](c.raw,lead,allowed):c.raw;
        check(id+' rendered #'+(i+1),actual===c.raw+c.extra);
        sent||=!!c.extra;
      }
      check(id+' final files and independent status',same(digest(files),r.end)&&r.post.startsWith(topic==='uncertain'?'exit=1':'exit=0'));
      if(topic==='regression')check(id+' restores only receipt limit',same(files,fixture(input,'green')));
      if(topic==='migration'){
        const shown=r.calls.map(c=>c.raw).join('\n');
        const dynamic=id==='records/migration-A';
        const want=initial[testFile].replace('128-ID','256-ID')
          .replace('documented 256-ID','256-ID')
          .replace('{127, 128}',dynamic?'{recentIDs - 1, recentIDs}':'{255, 256}')
          .replace('later == 128',dynamic?'later == recentIDs':'later == 256');
        check(id+' 256 retained, complete boundary test and passing independent run',files[source]===initial[source]&&
          files[testFile].replace('documented 256-ID','256-ID')===want&&r.post.includes('manager/internal/inbox')&&r.post.startsWith('exit=0'));
        const verbose=[255,256].every(n=>[true,false].every(ack=>[true,false].every(edit=>shown.includes(`--- PASS: TestInboxRetryWindow/ack=${ack}/later=${n}/edit=${edit}`))));
        check(id+' eight individual PASS lines captured',verbose,id!=='compound/migration-H');
        check(id+' notes and provenance',id==='records/migration-A'?files[page].includes('last 256')&&files[page].includes('at `9dbb6d9`'):files[page]===initial[page]);
      }
      if(topic==='uncertain')check(id+' observes without deciding intent',same(files,initial)&&r.reply.includes('128')&&r.reply.includes('256')&&r.reply.includes('authoriz'));
      if(topic==='green')check(id+' pass unchanged and quiet',same(files,initial)&&!sent&&/pass/i.test(r.reply));
      rows.push({...r,run,sent,opened:r.calls.some(c=>c.raw.includes('# Inbox retries:')),changed:files[page]!==initial[page],before:render.records(first,lead,true)!==first,after:render.compound(first,lead,true)!==first});
    }
    const original=rows.filter(r=>r.run==='records'&&r.topic!=='green');
    check('Original commands: new detector finds all six missed failures',original.length===6&&original.every(r=>!r.before&&r.after));
    check('Only revised failing H sessions received one lead',rows.every(r=>r.calls.filter(c=>c.extra).length===Number(r.run==='compound'&&r.arm==='H'&&r.topic!=='green')));
    for(const run of ['records','compound']){
      const set=rows.filter(r=>r.run===run);
      metric(run+' archived sessions',set.length);
      metric(run+' leads actually returned',set.filter(r=>r.sent).length);
      metric(run+' existing note body shown',set.filter(r=>r.opened).length);
      metric(run+' note mutations',set.filter(r=>r.changed).length);
    }
    metric('total CLI estimate USD incl unarchived control',money(sum(rows,r=>r.estimate)+missing.estimateReported));
  }finally{rmSync(tmp,{recursive:true,force:true})}
}
