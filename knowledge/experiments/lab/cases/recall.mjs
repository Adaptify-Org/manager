// Session search: does the first screen show the current fact, a stale value or noise?
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {tmpdir} from 'node:os';

// Messages in delivery order. The optional fourth element marks a superseded value.
const cases = [
  ['literal', 'artifact bucket', ['Use artifact bucket prod-24.', 'Where is the artifact bucket?'], 'prod-24'],
  ['case', 'release channel', ['Release Channel: canary-7.', 'Check the release channel.'], 'canary-7'],
  ['wording', 'assigned delivery zone', ['Assign delivery zone Λ-27 to Berlin.', 'Find the assigned delivery zone.'], 'Λ-27'],
  ['revised', 'checkout deadline', ['Set checkout deadline 13:15.', 'Correction: checkout deadline 18:20.', 'Confirm checkout deadline.'], '18:20', '13:15'],
  ['renamed', 'active export path', ['Set active export path /old-bin.', 'Correction: export path /new-bin.', 'Confirm active export path.'], '/new-bin', '/old-bin'],
  ['distractors', 'primary worker pool', ['Use worker pool cedar-15.', 'The test worker pool used amber-6.', 'The demo worker pool used dune-4.', 'Which primary worker pool?'], 'cedar-15'],
  ['depth', 'current build target', ['Use build target sdk-91.', 'Demo build target sdk-3.', 'QA build target sdk-4.', 'Lab build target sdk-5.', 'What is the current build target?'], 'sdk-91'],
  ['rephrased', 'service restart policy', ['On failure retry daemon six-times.', 'Which service restart policy?'], 'six-times'],
  ['wrong-scope', 'production storage region', ['Development storage region AZ-5.']],
  ['wrong-project', 'billing release date', ['Search release date 2032-01-03.']],
  ['absent', 'mail delivery cutoff', ['Move packaging to warehouse twelve.']],
  ['literal-symbols', 'v.*[2]', ['Build vX2 finished successfully.']],
];

function score(text, [, , messages, target, stale]) {
  const hits = text.split('\n').filter(line => /^m\d+ /.test(line));
  const first = hits.slice(0, 3);
  const position = target ? hits.findIndex(line => line.includes(target)) + 1 : 0;
  const obsolete = stale ? hits.findIndex(line => line.includes(stale)) + 1 : 0;
  return {bytes: Buffer.byteLength(text), hits: hits.length, position, obsolete,
    echo: !!target && first.some(line => line.startsWith(`m${messages.length} `)),
    visible: position > 0 && position <= 3,
    staleFirst: obsolete > 0 && obsolete <= 3 && (!position || obsolete < position)};
}

export default function ({input, check, metric, note}) {
  const root = 'third_party/gohand';
  const file = 'internal/loop/history.go';
  const source = input(`${root}/${file}`);
  const patch = input('benchmarks/search_lab/related.patch');
  const probe = input('benchmarks/search_lab/attention_test.go.in');
  input(`${root}/go.mod`);
  const tmp = mkdtempSync(join(tmpdir(), 'manager-recall-'));
  const env = {PATH:process.env.PATH, HOME:process.env.HOME, GOPROXY:'off', GOWORK:'off',
    GOENV:'off', GOTOOLCHAIN:'local', CGO_ENABLED:'0', LAB_INPUT:join(tmp,'in.json'), LAB_OUTPUT:join(tmp,'out.json')};
  const run = (cmd, args, cwd) => execFileSync(cmd, args, {cwd, env, timeout:60000, encoding:'utf8'});
  try {
    const go = run('go',['version'],root).trim();
    writeFileSync(env.LAB_INPUT, JSON.stringify(cases.map(([,query,messages])=>({query,messages}))));
    writeFileSync(join(tmp,'probe.txt'),probe);
    writeFileSync(join(tmp,'change.patch'),patch);
    const state = {go};
    for (const arm of ['exact','related']) {
      const src = join(tmp,`${arm}.txt`);
      writeFileSync(src,source);
      if (arm === 'related') run('patch',['-s','-f',src,join(tmp,'change.patch')],tmp);
      const overlay = join(tmp,'overlay.json');
      writeFileSync(overlay,JSON.stringify({Replace:{[resolve(root,file)]:src,
        [resolve(root,'internal/loop/lab_history_window_test.go')]:join(tmp,'probe.txt')}}));
      rmSync(env.LAB_OUTPUT,{force:true});
      run('go',['test','-mod=readonly','-overlay',overlay,'-run','^TestLabHistoryWindow$','-count=1','./internal/loop'],root);
      const answers=JSON.parse(readFileSync(env.LAB_OUTPUT,'utf8'));
      check(`${arm}: complete query set`, answers.length, cases.length);
      check(`${arm}: pending messages excluded`, answers.every(t=>!t.includes('PRIVATE-PENDING')));
      const rows=cases.map((c,i)=>({name:c[0],...score(answers[i],c)}));
      state[arm]=rows;
      const positive=rows.filter((_,i)=>cases[i][3]);
      const negative=rows.filter((_,i)=>!cases[i][3]);
      metric(`${arm} current in top 3`,positive.filter(r=>r.visible).length);
      metric(`${arm} stale before current`,positive.filter(r=>r.staleFirst).length);
      metric(`${arm} false hits`,negative.filter(r=>r.hits).length);
      metric(`${arm} response bytes`,rows.reduce((s,r)=>s+r.bytes,0));
      check(`${arm}: exact lookup still available`,rows[0].visible);
      check(`${arm}: punctuation stays literal`,rows.at(-1).hits,0);
      if (arm==='exact') state.literal=answers;
      else {
        check('Literal hits retain their original order',answers.every((t,i)=>state.literal[i]==='No matching history.' || t.startsWith(state.literal[i])));
        check('No more than three additional excerpts',rows.every((r,i)=>r.hits-state.exact[i].hits<=3));
        delete state.literal;
      }
    }
    note('8 answerable queries, 4 negatives. Top 3 includes echoed questions. Stale-first counts a stale value ahead of, or without, its correction.');
    note('Synthetic history, real Go lookup. Measures visible evidence, not model attention or task success.');
    return state;
  } finally { rmSync(tmp,{recursive:true,force:true}); }
}
