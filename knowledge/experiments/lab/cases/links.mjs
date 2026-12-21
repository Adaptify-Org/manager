// Real documents: can a related note be found when its explicit citation is hidden?
export default async function ({edda, input, check, metric, note}) {
  const create = await edda();
  const groups = {
    'working-context':['README','session-recovery','terminal-comparison','gohand','engineering','evidence',
      'quality/README','quality/short/README','quality/merged/README'],
    'partner-adaptation':['README','attention','pager','freehand','longitudinal','spontaneous'],
    'collaboration':['README','commitments','realtime','discovery','manager-board','awareness'],
    'partner-intent':['README'], 'goldfish':['README'], 'attention-trial':['README','cost-results/README'],
  };
  const ids = Object.entries(groups).flatMap(([group,files])=>files.map(f=>`knowledge/experiments/${group}/${f}.md`));
  const docs = ids.map(id=>({id,markdown:input(id)}));
  const source = create(docs);
  const body = docs.map(d=>d.markdown.replace(/```[\s\S]*?```/g,' ').replace(/!?\[[^\]]*\]\([^)]+\)/g,' ')
    .replace(/`[^`]*`/g,' ').replace(/https?:\/\/\S+/g,' ').replace(/^\s*\|.*$/gm,' ')
    .replace(/\s+/g,' ').trim());
  // Use anonymous IDs, no filenames, labels, links or graph access in the ranker.
  const search = create(body.map((markdown,i)=>({id:`item${i}`,markdown,references:[]})));
  const ranks = body.map((text,i)=>search.find(text.slice(0,400)).map(hit=>Number(hit.id.slice(4))).filter(j=>j!==i).slice(0,3));
  let questions=0, targets=0, hits=0, shown=0, mutualHits=0, mutualShown=0;
  const outcomes=[];
  for (const [i,id] of ids.entries()) {
    const answers=source.references(id).filter(r=>r.status==='present').map(r=>ids.indexOf(r.id));
    if (!answers.length) continue;
    const candidates=ranks[i];
    const mutual=candidates.filter(j=>ranks[j].includes(i));
    questions++; targets+=answers.length; shown+=candidates.length; mutualShown+=mutual.length;
    hits+=answers.filter(j=>candidates.includes(j)).length;
    mutualHits+=answers.filter(j=>mutual.includes(j)).length;
    outcomes.push({source:id,expected:answers.map(j=>ids[j]),suggested:candidates.map(j=>ids[j]),mutual:mutual.map(j=>ids[j])});
  }
  check('All documents available',docs.length,25);
  check('Real citations available',targets>0);
  check('Mutual suggestions are a subset',mutualHits<=hits && mutualShown<=shown);
  metric('documents',ids.length);metric('queries with citations',questions);metric('hidden citations',targets);
  metric('top three suggestions',shown);metric('top three recovered',hits);
  metric('mutual suggestions',mutualShown);metric('mutual recovered',mutualHits);
  // Post-hoc paired comparison: spend the same number of slots per source,
  // but use unfiltered search order instead of selecting reciprocal results.
  const prefixHits = outcomes.reduce((n,r)=>n+r.suggested.slice(0,r.mutual.length).filter(id=>r.expected.includes(id)).length,0);
  metric('same-budget prefix recovered',prefixHits);
  note('Same-budget prefix is a post-hoc control using the mutual selection count per source.');
  note('Existing citations are a proxy, not exhaustive relevance labels. Not a held-out model evaluation.');
  return {outcomes};
}
