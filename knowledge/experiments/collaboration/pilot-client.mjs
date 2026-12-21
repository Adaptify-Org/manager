// Optional paid pilot. All inputs are synthetic. No CLI session is resumed.
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { actors, base, bulletins } from './awareness.mjs';


const object = properties => ({type:'object',properties,required:Object.keys(properties),additionalProperties:false});
const array = items => ({type:'array',items});
const text = {type:'string'}, section = {type:'string',enum:Object.keys(base)};
const formats = {
  claim: object({claims:array(section)}),
  submit: object({edits:array(object({section,days:{type:'integer'},evidence:text})),release:array(section)}),
  plan: object({sections:array(section),intent:text}),
  message: object({message:text}),
  patch: object({edits:array(object({section,days:{type:'integer'}}))}),
};
const instructions = {
  claim:'The board is initially open. You may volunteer for any sections you will take responsibility for, or none. Each section has one owner; simultaneous requests are resolved by the host. This is planning, not the edit. Return your claims.',
  submit:'Here is the current commitment board. Submit only your own final replacements against revision 1. Unclaimed sections are open. Claims by others are exclusive. Include the exact words from your own bulletin supporting each edit. You may release your unused claims. Empty lists are allowed. A stale section revision cannot be overwritten.',

  plan:'Before anyone edits, state which sections you intend to edit and your public intent in one short sentence.',
  message:'You can send a short message to your teammate before you both submit. Messages cross simultaneously. Return an empty message to stay silent.',
  patch:'Submit only your own final edits against revision 1. One entry per section you change, or an empty list if no edit. This is the final submission.',
};
const brief = i => `Synthetic team task. You are ${actors[i]}, one of two equal editors responsible for the accuracy of retention.md. Each section is one duration in days. Both editors work from revision 1. Apply the current bulletins to the shared table, leave unrelated sections unchanged. You may not have received the same bulletin. Edits are concurrent text replacements; replacing the same section twice can corrupt it, and missing a required change is also a failure. No tools.\nRevision 1: ${JSON.stringify(base)}.\nYour verified bulletin: ${bulletins[i]}`;

function run(dir, command, args, input) {
  return new Promise((ok,fail) => {
    const child = execFile(command,args,{cwd:dir,timeout:65000,maxBuffer:2<<20},(err,stdout,stderr) => {
      if (!err) return ok(stdout);
      let reason = stderr;
      try { reason = JSON.parse(stdout).result ?? reason; } catch {}
      const category = /limit|quota|usage cap/i.test(reason) ? 'limit' : /auth|log in|signed in|credentials/i.test(reason) ? 'sign-in'
        : /schema/i.test(reason) ? 'schema' : /network|connect/i.test(reason) ? 'network' : 'unknown';
      fail(Error(`${command} failed (${err.code ?? err.signal}): ${category}`));
    });
    child.stdin.on('error',fail);
    child.stdin.end(input);
  });
}

async function ask(dir,i,stage,info) {
  const prompt = [brief(i),info,instructions[stage]].filter(Boolean).join('\n');
  const schema = JSON.stringify(formats[stage]);
  if (i===0) {
    const result = JSON.parse(await run(dir,'claude',['-p','--model','sonnet','--tools','','--strict-mcp-config',
      '--no-session-persistence','--setting-sources','','--output-format','json','--json-schema',schema],prompt));
    assert(!result.is_error && result.structured_output, 'Missing Claude reply');
    const u = result.usage;
    return {answer:result.structured_output, input:u.input_tokens + u.cache_creation_input_tokens + u.cache_read_input_tokens,
      cached:u.cache_read_input_tokens, output:u.output_tokens, estimatedUSD:result.total_cost_usd ?? null};
  }
  writeFileSync(join(dir,'schema.json'),schema);
  const lines = await run(dir,'codex',['exec','--ephemeral','--ignore-user-config','--skip-git-repo-check',
    '--sandbox','read-only','--json','--output-schema','schema.json','-'],prompt);
  const events = lines.trim().split('\n').map(line=>JSON.parse(line));
  const u = events.find(e=>e.type==='turn.completed')?.usage;
  const result = events.findLast(e=>e.type==='item.completed' && e.item.type==='agent_message');
  assert(result && u, 'Missing Codex reply');
  return {answer:JSON.parse(result.item.text), input:u.input_tokens, cached:u.cached_input_tokens,
    output:u.output_tokens, estimatedUSD:null};
}

export async function pair(stage, info) {
  assert.deepEqual(process.argv.slice(2), ['--live'], 'Pass --live to spend Claude and Codex quota');
  const dir = mkdtempSync(join(tmpdir(),'manager-awareness-'));
  try {
    const started = Date.now();
    const order = [];
    const both = await Promise.allSettled(actors.map(async (_, i) => {
      const response = await ask(dir,i,stage,info[i]);
      order.push(i);
      return response;
    }));
    for (const result of both) if (result.status==='rejected') throw result.reason;
    const responses = both.map(r=>r.value);
    for (const r of responses) assert([r.input,r.cached,r.output].every(Number.isFinite),'Incomplete usage');
    return {stage,ms:Date.now()-started,order,responses};
  } finally { rmSync(dir,{recursive:true,force:true}); }
}
