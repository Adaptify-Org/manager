// When does a public observation become a private ready signal? Edda + Manager queue.
import {execFileSync} from 'node:child_process';
import {route} from '../signals/route.mjs';

export default async function ({edda,input,hash,check,metric,note}) {
  const dir='knowledge/experiments/lab/signals';
  for (const file of [dir+'/route.mjs',dir+'/queue.go',dir+'/wait.go','runtime/inbox.go','internal/inbox/inbox.go','go.mod']) input(file);
  const create=await edda();
  const finding='knowledge/understanding/inbox.md';
  const code='internal/inbox/inbox.go', tests='internal/inbox/inbox_test.go', other='internal/direct/history_test.go';
  const record=id=>{
    const text=input(id);
    return {id,revision:hash(text),...(id.endsWith('.md')?{markdown:text}:{paragraphs:[text]})};
  };
  const base=[code,tests,other].map(record), page=record(finding);
  const before=create(base), after=create([...base,page]);
  const send=(anchors,work=after,prior=before)=>route(work,prior,anchors,hash);
  const match=send([code]), both=send([code,tests]);
  check('Two direct anchors produce a single pointer',both,match);
  check('Only an identity crosses into the queue',match.map(m=>JSON.parse(m.message)),[{id:finding,revision:page.revision}]);
  check('Search reaches the note without a subscription',after.find('inbox replacement ready').some(h=>h.id===finding));
  check('Missing anchor cannot route an unresolved reference',send([code],create([page])),[]);
  check('Reader lacking the finding sees no signal',send([code],before),[]);
  const changed=create([...base,{...page,markdown:page.markdown+'\nRevision fixture.',revision:hash(page.markdown+'\nRevision fixture.')}]);
  const update=send([code],changed,after);
  const trials={
    interested:{count:1,messages:match}, unrelated:{count:1,messages:send([other])},
    passive:{count:1,messages:send([])}, manual:{count:0,messages:match}, batch:{count:2,messages:match},
    unchanged:{count:1,messages:send([code],after,after)}, retry:{count:1,messages:[...match,...match]},
    revised:{count:1,messages:[...match,...update]},
  };
  const result=JSON.parse(execFileSync('go',['run','./'+dir],{timeout:60000,encoding:'utf8',
    input:JSON.stringify({trials:Object.values(trials),pointer:match[0]}),env:{PATH:process.env.PATH,HOME:process.env.HOME,
      GOPROXY:'off',GOWORK:'off',GOENV:'off',GOTOOLCHAIN:'local',CGO_ENABLED:'0'}}));
  const rows=Object.fromEntries(Object.keys(trials).map((key,i)=>[key,result.rows[i]]));
  for (const [k,v] of Object.entries(rows)) {
    const pending=Number(['interested','manual','batch','retry','revised'].includes(k));
    const ready=Number(['interested','retry','revised'].includes(k));
    const ids=ready?[(k==='revised'?update:match)[0].id]:[];
    check(k+' automatic inspection',v,{pending,ready,urgent:0,duplicates:Number(k==='retry'),ids});
  }
  check('Newer version has distinct identity',update[0].id!==match[0].id);
  for (const k of ['interested','unrelated','passive','manual','batch']) metric(k+' ready',rows[k].ready);
  metric('retry duplicates',rows.retry.duplicates);
  check('Waiting client receives the exact pointer in one project only',result.wake,{ready:1,otherPending:0,processes:0,samePointer:true});
  metric('waiting client ready',result.wake.ready);
  metric('workers launched',result.wake.processes);
  note('One published note; identical visibility. Opt-in links and thresholds are fixtures, not inferred Actor intent. No worker starts.');
  return {finding,revision:page.revision,rows,wake:result.wake};
}
