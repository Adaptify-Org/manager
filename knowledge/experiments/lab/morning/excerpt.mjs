// Edda-ranked whole Go blocks, capped at the measured UTF-8 bytes of the Opus draft.
export function excerpt(createWorkspace,source,question,budget) {
  const blocks=source.split(/\n\s*\n/).map(s=>s.trim()).filter(Boolean);
  const graph=createWorkspace(blocks.map((text,i)=>({id:`block${i}`,paragraphs:[text]})));
  const picked=[];
  for(const {id} of graph.find(question)) {
    const text=blocks[Number(id.slice(5))];
    if(Buffer.byteLength([...picked,text].join('\n\n'))<=budget) picked.push(text);
  }
  return picked.join('\n\n');
}
