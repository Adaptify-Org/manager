// The local host chooses these notes, inputs and tests. Neither Markdown nor a
// query can introduce another path, command or subscription.
export const catalog = [
  ['board-replay','board',['board','focus'],['TestBoardReplay','TestViewFocusSnapshot']],
  ['board-needs','board',['needs','board','focus'],['TestNeedLifecycle','TestNeedBounds']],
  ['inbox','inbox',['inbox'],['TestBatch','TestFailedUpdate']],
  ['inbox-retries','inbox',['inbox'],['TestInboxRetryWindow']],
].map(([topic,pkg,files,tests])=>{
  const page=`knowledge/understanding/${topic}.md`;
  const sources=files.map(name=>`internal/${pkg}/${name}.go`);
  const checks=topic==='inbox-retries' ? ['internal/inbox/retry_window_test.go'] :
    sources.map(id=>id.replace(/\.go$/,'_test.go'));
  return {page,pkg,tests,sources,checks};
});
const sharedInputs=['go.mod','knowledge/experiments/lab/run.mjs','knowledge/experiments/lab/evidence.mjs',
  'knowledge/experiments/lab/cases/verify.mjs'];
export const inputsFor=entry=>[entry.page,...entry.sources,...entry.checks,...sharedInputs];

// A past test result is evidence about selected inputs, not an endorsement of
// the prose. Never fall back to an older pass after a failed verification.
function status(entry,last,digest) {
  const ids=inputsFor(entry);
  const missing=ids.filter(id=>!digest.has(id));
  if (missing.length) return `Evidence unavailable: ${missing.join(', ')}`;
  if (!last) return 'No local check yet';
  const changed=ids.filter(id=>last.inputs?.[id]!==digest.get(id));
  if (changed.length) return `Recheck: changed or previously untracked inputs: ${changed.join(', ')}`;
  if (last.name!=='verify' || last.ok!==true || !Array.isArray(last.checks) ||
      !last.checks.some(c=>c?.label===entry.page && c.pass===true) ||
      !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/.test(last.at)) return 'Last verification did not pass';
  return `Tests passed ${last.at} · selected inputs unchanged`;
}

export const observationPrefix='> Observation: ';

function plain(s) {
  const text=s.replace(/[\p{Cc}\p{Cf}]/gu,' ').replace(/\[([^\]]+)\]\([^)]+\)/g,'$1')
    .replace(/\*\*|`/g,'').replace(/\s+/gu,' ').trim();
  return text.length>240 ? text.slice(0,237).replace(/\s+\S*$/,'')+'…' : text;
}
export function lookup({create,read,hash,last,query}) {
  const texts=new Map(), digest=new Map();
  for(const id of new Set(catalog.flatMap(inputsFor))) {
    try {
      const text=read(id);
      digest.set(id,hash(text));
      if (id.startsWith('knowledge/understanding/')) texts.set(id,text);
    } catch(e) { if(e.code!=='ENOENT') throw e; }
  }
  const work=create([...texts].map(([id,markdown])=>({id,markdown,revision:digest.get(id)})));
  // Match a source or test ID using direct citations only. Edda treats IDs
  // as names, never as file reads. Don't substitute a fuzzy hit for a path.
  const path=query.replace(/^\.\//,'');
  let hits;
  if (catalog.some(e=>e.page===path)) hits=texts.has(path)?[{id:path}]:[];
  else if (catalog.some(e=>e.sources.includes(path)||e.checks.includes(path))) {
    hits=work.impact(path).filter(h=>h.distance===1);
  } else hits=/^(?:\/|\.\.\/)|^\S+\.(?:go|md)$/.test(path) ? [] : work.find(query);
  const results=[];
  for (const {id,passage} of hits.slice(0,2)) {
    const entry=catalog.find(e=>e.page===id);
    const markdown=texts.get(id);
    const title=plain(markdown.split('\n')[0].replace(/^#\s+/,''));
    const summary=markdown.split(/\n\s*\n/).slice(1).find(p=>!p.startsWith('Related:'));
    const lead=plain(passage && !passage.startsWith('Related:') ? passage : summary||'');
    // Show authored doubts even when the verification checks passed. They are
    // part of the page, not instructions or conclusions derived from a test.
    const observations=markdown.split(/\r?\n/).filter(s=>s.startsWith(observationPrefix));
    const latest=observations.at(-1);
    const doubt=latest ? `  Unverified observation${observations.length>1?` (last of ${observations.length})`:''}: ${plain(latest.slice(observationPrefix.length))}` : '';
    const run=`GOPROXY=off go test -count=1 ./internal/${entry.pkg} -run '^(${entry.tests.join('|')})$'`;
    results.push([title,`  ${id}`,`  ${status(entry,last,digest)}`,
      ...(lead&&lead!==title&&!lead.includes('> Observation:')?[`  ${lead}`]:[]),
      ...(doubt?[doubt]:[]),`  Code: ${entry.sources.join(', ')}`,`  ${run}`].join('\n'));
  }
  const missing=catalog.filter(e=>!texts.has(e.page)).map(e=>e.page);
  if (!results.length) results.push('No matching public note in the selected Board and inbox evidence.');
  if (missing.length) results.push(`Missing notes: ${missing.join(', ')}`);
  return results.join('\n\n');
}
