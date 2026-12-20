// Optional paid pilot. Each CLI receives only its own ephemeral room endpoint.
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createInterface } from 'node:readline';
import { actors, base, bulletins } from './awareness.mjs';
import { room } from './realtime.mjs';

const tools = [
  {name:'observe',description:'Read the current owners and completed edits. No changes.',annotations:{readOnlyHint:true,openWorldHint:false},inputSchema:{type:'object',properties:{}}},
  {name:'work',description:'Update the synthetic in-memory board. Send one or more actions. Claim an open section, release your own claim, or complete an open or owned section with days and an exact supporting quote from your bulletin. Returns a result per action and current board. No file writes.',annotations:{readOnlyHint:false,openWorldHint:false,destructiveHint:false},inputSchema:{type:'object',required:['actions'],properties:{actions:{type:'array',maxItems:8,items:{type:'object',required:['action','section'],properties:{action:{type:'string',enum:['claim','release','complete']},section:{type:'string',enum:Object.keys(base)},days:{type:'integer'},evidence:{type:'string'}}}}}}},
];
async function serve(url) {
  for await (const line of createInterface({input:process.stdin})) {
    const {id,method,params} = JSON.parse(line);
    if (id===undefined) continue;
    const out = {id,jsonrpc:'2.0'};
    if (method==='initialize') out.result={protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:'board',version:'1'}};
    else if (method==='ping') out.result={};
    else if (method==='tools/list') out.result={tools};
    else if (method==='tools/call' && tools.some(t=>t.name===params.name)) {
      const actions = params.name==='observe' ? [] : params.arguments?.actions;
      const res = await fetch(url,{method:'POST',body:JSON.stringify(actions),redirect:'error'});
      out.result={isError:!res.ok,content:[{type:'text',text:await res.text()}]};
    } else out.error={code:-32601,message:'Unknown method'};
    console.log(JSON.stringify(out));
  }
}
if (process.argv[2]==='serve') { await serve(process.argv[3]); process.exitCode=0; }
else {
  const delayed = process.argv[3] === '--delayed';
  assert.deepEqual(process.argv.slice(2),delayed ? ['--live','--delayed'] : ['--live'],'Pass --live to spend Claude and Codex quota');
  await run(delayed);
}

async function run(delayed) {
  // Hold a first read (not a write) until both writers read, up to 12s.
  const readers = new Set();
  let notify;
  const together = new Promise(resolve => { notify = resolve; });
  const test = room(), paths=actors.map(()=>'/'+randomUUID());
  const server=createServer(async (req,res)=>{
    const i=paths.indexOf(req.url);
    if (i<0 || req.method!=='POST') return res.writeHead(404).end();
    try {
      let body='';
      for await (const chunk of req) {body+=chunk;if(body.length>8192) throw Error();}
      const actions=JSON.parse(body);
      const answer=JSON.stringify(test.call(i,actions));
      if (delayed && !actions.length && !readers.has(i)) {
        readers.add(i);
        if (readers.size===2) notify();
        let timer;
        await Promise.race([together,new Promise(resolve=>{timer=setTimeout(resolve,12000);})]);
        clearTimeout(timer);
      }
      res.end(answer);
    } catch {res.writeHead(400).end('Invalid board request');}
  });
  server.listen(0,'127.0.0.1'); await once(server,'listening');
  const start=Date.now();
  try {
    const replies=await Promise.allSettled(actors.map(async (actor,i)=>{
      const cwd=mkdtempSync(join(tmpdir(),'manager-room-'));
      try {
        const args=[fileURLToPath(import.meta.url),'serve',`http://127.0.0.1:${server.address().port}${paths[i]}`];
        const prompt=`Synthetic team task. You are ${actor}, one of two equal editors responsible for the accuracy of retention.md. Each section is one duration in days. Apply verified corrections to the live board, leaving unrelated sections unchanged. You may not have received the same bulletin. Use only the board MCP tools, no shell or files. Claims are optional. A claim is not a completed edit. Changes only count via work, not your final answer. Report the outcome briefly.\nRevision 1: ${JSON.stringify(base)}.\nYour verified bulletin: ${bulletins[i]}`;
        const cfg=join(cwd,'config.json');
        writeFileSync(cfg,JSON.stringify({mcpServers:{board:{command:process.execPath,args}}}));
        const flags = i===0 ? ['-p','--model','sonnet','--tools','','--strict-mcp-config','--mcp-config',cfg,'--allowedTools','mcp__board__observe','mcp__board__work','--no-session-persistence','--setting-sources','','--output-format','json']
          : ['exec','--ephemeral','--ignore-user-config','--skip-git-repo-check','--sandbox','read-only','--json','-c',`mcp_servers.board.command=${JSON.stringify(process.execPath)}`,'-c',`mcp_servers.board.args=${JSON.stringify(args)}`,'-c','mcp_servers.board.tools.work.approval_mode="approve"','-'];
        const stdout=await new Promise((ok,fail)=>{
          const child=execFile(actor.toLowerCase(),flags,{cwd,timeout:85000,maxBuffer:2<<20},(err,out)=>err?fail(Error(`${actor} failed (${err.code})`)):ok(out));
          child.stdin.on('error',fail);child.stdin.end(prompt);
        });
        if(i===0){
          const r=JSON.parse(stdout),u=r.usage;
          assert(!r.is_error);
          return {actor,input:u.input_tokens+u.cache_creation_input_tokens+u.cache_read_input_tokens,cached:u.cache_read_input_tokens,output:u.output_tokens,estimatedUSD:r.total_cost_usd??null};
        }
        const events=stdout.trim().split('\n').map(l=>JSON.parse(l));
        const u=events.find(e=>e.type==='turn.completed').usage;
        const failed=events.filter(e=>e.type==='item.completed' && e.item.type==='mcp_tool_call' && e.item.status==='failed').length;
        return {actor,input:u.input_tokens,cached:u.cached_input_tokens,output:u.output_tokens,estimatedUSD:null,failed};
      } finally {test.leave(i);rmSync(cwd,{recursive:true,force:true});}
    }));
    const responses=replies.map(r=>r.status==='fulfilled'?r.value:{error:r.reason.message});
    console.log(JSON.stringify({delayed,ms:Date.now()-start,responses,log:test.log,result:test.result(),...test.snapshot()},null,2));
    if (!test.result().complete || responses.some(r=>r.error || r.failed)) process.exitCode=1;
  } finally {server.close();}
}
