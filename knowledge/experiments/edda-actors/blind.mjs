import {json} from 'node:stream/consumers';
import {pathToFileURL} from 'node:url';
import {createHash} from 'node:crypto';
import assert from 'node:assert/strict';
const [, , api, mode] = process.argv;
const {createWorkspace} = await import(pathToFileURL(api));
const input = await json(process.stdin);
const emit = obj => console.log(JSON.stringify(obj));
if (mode === 'prepare') {
  const ids = Object.keys(input);
  const workspace = createWorkspace(ids.map(id=>({id,markdown:input[id]})));
  // Strip whole link labels too; never give the rankers filenames, page IDs or target labels.
  const docs = ids.map(id=>input[id].replace(/```[\s\S]*?```/g,' ').replace(/!?\[[^\]]*\]\([^)]*\)/g,' ')
    .replace(/`[^`]*`/g,' ').replace(/https?:\/\/\S+/g,' ').replace(/^[ \t]*\|.*$/gm,' ')
    .split(/\n\s*\n/).map(p=>p.replace(/[*#_]/g,'').replace(/\s+/g,' ').trim()).filter(p=>p.length>30).map(p=>p.slice(0,320)));
  assert(docs.every(d=>d.length));
  const cases=[];
  for(const [i,id] of ids.entries()) {
    const targets=workspace.references(id).filter(r=>r.status==='present').map(r=>ids.indexOf(r.id));
    if(targets.length)cases.push({kind:'link',source:i,targets,query:docs[i].slice(0,2).join(' ').slice(0,400)});
  }
  const questions=[
   ['What happens to earlier commitments if I start talking about something else?', 'decisions/lazy-swarm.md'],
   ['Does a reply settle a disagreement or give consent to act?', 'decisions/needs.md'],
   ['Can a reviewer still see a patch if access has since been withdrawn?', 'decisions/handoff.md'],
   ['How can two writers volunteer without both editing the same section?', 'collaboration/commitments.md'],
   ['Did two assistants divide the filter implementation and its unit checks?', 'collaboration/manager-board.md'],
   ['Can a successor catch an outdated retention period by consulting the original policy?', 'working-context/README.md'],
   ['How do I resume after a failed provider request without losing earlier messages?', 'working-context/session-recovery.md'],
   ['Can a partner adjust when an incident alert must fit fewer bytes?', 'partner-adaptation/pager.md'],
   ['Do old preferences persist after a policy reversal in a new chat?', 'partner-adaptation/longitudinal.md'],
   ['Does agreeing with a proposed fix authorize modifying the repository?', 'partner-intent/README.md'],
   ['When is asking a fresh reviewer worth the extra call?', 'goldfish/README.md'],
   ['How do two writers reconcile contradictory edits to a shared document?', 'collaboration/README.md'],
  ];
  for(const [query,end] of questions){const target=ids.findIndex(id=>id.endsWith(end));assert(target>=0);cases.push({kind:'question',targets:[target],query});}
  for(const query of ['How can I change camera focus during a time lapse?', 'Who reviews a contested insurance claim?', 'Can I book a shared meeting room after lunch?', 'How do I recover a lost boarding pass?'])cases.push({kind:'control',targets:[],query});
  emit({input:{docs,queries:cases.map(c=>c.query)},key:{ids,cases,digest:createHash('sha256').update(JSON.stringify(input)).digest('hex')}});
} else if(mode==='score'){
  const {ids,cases,digest}=input.key;
  for (const ranks of [input.lexical,input.semantic]) {
    assert.equal(ranks.length, cases.length);
    for (const r of ranks) {
      assert(r.every(j => Number.isInteger(j) && ids[j]) && new Set(r).size === r.length);
    }
  }
  const totals={};const rows=[];
  for(const [i,c] of cases.entries()){
    const ranks=[input.lexical[i],input.semantic[i]].map(r=>r.filter(j=>j!==c.source));
    // Equal-weight reciprocal rank fusion. No fitted weights or label-based thresholds.
    const score=j=>ranks.reduce((s,r)=>s+(r.includes(j)?1/(1+r.indexOf(j)):0),0);
    const fused=[...new Set(ranks.flat())].sort((a,b)=>score(b)-score(a)||a-b);
    const pair=ranks[0][0]===ranks[1][0]?ranks[0].slice(0,1):[];
    const row={kind:c.kind,query:c.query,source:ids[c.source],targets:c.targets.map(j=>ids[j])};
    for (const [name,r] of Object.entries({edda:ranks[0],local:ranks[1],fusion:fused,agreement:pair})){
      const t=totals[`${c.kind}/${name}`]??={cases:0,targets:0,offered:0,top1:0,top3:0};
      t.cases++;t.targets+=c.targets.length;t.offered+=Number(r.length>0);t.top1+=Number(c.targets.includes(r[0]));t.top3+=r.slice(0,3).filter(j=>c.targets.includes(j)).length;
      row[name]=r.slice(0,3).map(j=>ids[j]);
    }
    rows.push(row);
  }
  console.log(JSON.stringify({digest,totals,rows},null,2));
} else throw new Error('unknown mode');
