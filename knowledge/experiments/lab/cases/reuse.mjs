// Reuse a measured Board result only when its dependencies and claim still match.
import {execFileSync} from 'node:child_process';
import {mkdtempSync, mkdirSync, writeFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, dirname} from 'node:path';

const revisions = [
  '2c9a60dcd3b69a312c7c5aa5e5a68210da91095d',
  'a3ede120ddc32c36ef88f2eba62085cbf0734790',
  '9dbb6d9630aa6f8026ead16b586e625d03772260',
];
const requests = [{finding:'Checked'}, {need:'Review?'}, {reserve:'api/check'}, {trail:'Stopped'}];
const visits = [[0,'claimed'], [1,'claimed'], [2,'claimed'], [2,'claimed'], [2,'absent'], [2,'absent']];
const methods = ['rerun','operation','commit','sources'];
const mod = 'module manager\n\ngo 1.26.0\n';

// The reader has no tool, filesystem or variable path input. A hit returns a
// past observation; it never grants a right to publish or replays an action.
function lookup(method, q, receipts) {
  const key = method === 'rerun' ? null : method === 'operation' ? q.operation :
    JSON.stringify([q[method], q.environment, q.claim, q.request]);
  return {key, hit: key === null ? undefined : receipts.find(r => r.key === key)};
}

export default function ({input, hash, check, metric, note}) {
  input('knowledge/experiments/lab/reuse/plan.md');
  const probe = input('knowledge/experiments/lab/reuse/probe.go.txt');
  const tmp = mkdtempSync(join(tmpdir(),'manager-reuse-'));
  try {
    const env = {PATH:process.env.PATH, HOME:tmp, GOWORK:'off', GOENV:'off', GOPROXY:'off',
      GOTOOLCHAIN:'local', CGO_ENABLED:'0', GIT_NO_REPLACE_OBJECTS:'1', GIT_TERMINAL_PROMPT:'0',
      GIT_CONFIG_GLOBAL:'/dev/null', GIT_CONFIG_NOSYSTEM:'1', GIT_NO_LAZY_FETCH:'1'};
    function run(cmd,args,cwd='.') {
      return execFileSync(cmd,args,{cwd, env, timeout:60000,encoding:'utf8',stdio:['ignore','pipe','pipe']});
    }
    const toolchain = run('go',['env','GOVERSION','GOOS','GOARCH']).trim().split('\n');
    const environment = hash(JSON.stringify([hash(probe),mod,toolchain,env.CGO_ENABLED]));
    const builds = revisions.map((commit,i) => {
      const cwd = join(tmp,String(i));
      mkdirSync(cwd);
      writeFileSync(join(cwd,'main.go'),probe);
      writeFileSync(join(cwd,'go.mod'),mod);
      const manifest = {};
      const paths = run('git',['ls-tree','-r','--name-only',commit,'internal/board','internal/privatejson'])
        .trim().split('\n').filter(id => id.endsWith('.go') && !id.endsWith('_test.go'));
      if (!paths.includes('internal/board/board.go') || !paths.includes('internal/privatejson/read.go')) throw Error('Incomplete source');
      for (const id of paths) {
        if (!/^internal\/(board|privatejson)\/[a-z_]+\.go$/.test(id)) throw Error('Unexpected path');
        const text = run('git',['show',`${commit}:${id}`]);
        manifest[id] = hash(text);
        mkdirSync(join(cwd,dirname(id)),{recursive:true});
        writeFileSync(join(cwd,id),text);
      }
      run('go',['build','-trimpath','-buildvcs=false','-o','probe','.'],cwd);
      return {commit, manifest, sources:hash(JSON.stringify(manifest))};
    });
    check('Documentation change leaves probe sources identical',builds[0].sources,builds[1].sources);
    check('API change invalidates source identity',builds[1].sources!==builds[2].sources);
    const queries = visits.flatMap(([build,claim],v) => requests.map(body => ({visit:v+1,build,claim,
      operation:Object.keys(body)[0],request:JSON.stringify(body),environment,
      commit:builds[build].commit,sources:builds[build].sources})));
    const execute = q => {
      const result = run('./probe',[q.claim,q.request],join(tmp,String(q.build))).trim();
      if (!['unsupported','claim_required','finding','need','reserved','trail'].includes(result)) throw Error('Unexpected Board result');
      return result;
    };
    const arms = {};
    for (const method of methods) {
      const receipts = [];
      arms[method] = queries.map(q => {
        const {key,hit} = lookup(method, q, structuredClone(receipts));
        if (hit) return {answer:hit.answer, from:hit.visit};
        const answer=execute(q);
        if (key !== null) receipts.push({key,visit:q.visit,answer});
        return {answer};
      });
    }
    // Grade only after every arm is complete. No policy sees the grading key.
    const truth = queries.map(execute);
    check('Fresh reference executions',truth.length,24);
    const scores = {};
    for (const [method,rows] of Object.entries(arms)) {
      const stale = rows.flatMap((row,i)=>row.answer===truth[i]?[]:[i]);
      const calls = rows.filter(row=>!row.from).length;
      const correctReuse = rows.filter((row,i)=>row.from && row.answer===truth[i]).length;
      scores[method]={calls,correctReuse,stale};
      metric(`${method} executions`,calls);
      metric(`${method} wrong`,stale.length);
    }
    check('Rerun agrees with reference',scores.rerun.stale,[]);
    check('Source-bound reuse retains correctness',scores.sources.stale,[]);
    check('Fewer executions than commit-bound reuse',scores.sources.calls<scores.commit.calls);
    check('Claim loss changes a previously accepted finding',truth[12]==='finding' && truth[16]==='claim_required');
    note('Controlled replay of real Go code; scripted successors, not reasoning models. Build and 24 reference executions excluded from arm counts.');
    note(`Source-bound reuse: ${scores.sources.correctReuse} correct hits. Operation-only: ${scores.operation.stale.length} wrong answers.`);
    return {builds,toolchain,queries,arms,truth,scores};
  } finally {rmSync(tmp,{recursive:true,force:true});}
}
