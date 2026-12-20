// A lab-only result decorator. Supply a bounded already-authorized snapshot,
// never paths or file reads inferred from the shell command or its output.
const safe=id=>typeof id==='string'&&id.length<=140&&id.split('/').every(p=>/^[\w-][\w.-]*$/.test(p));
function literal(line){
  // Recognize plain output, cat -n, grep/rg with one optional file prefix.
  return line.replace(/^(?:[\w./-]+:)?\s*\d+(?::|\t)/,'').replace(/^(?:\.\/)?[\w./-]+\.(?:js|go|json|md):/,'').trim();
}
export function hints(create,initial,allowed){
  const ids=Object.keys(initial).filter(id=>safe(id)&&allowed(id));
  const pages=ids.filter(id=>id.startsWith('knowledge/')&&id.endsWith('.md'));
  const index=create(ids.map(id=>pages.includes(id)?{id,markdown:initial[id]}:{id,paragraphs:['source']}));
  const anchors=new Map(),seen=new Set();
  for(const id of ids)for(const raw of initial[id].split('\n')){
    const line=raw.trim();
    if(line.length<24||line.length>300)continue;
    if(anchors.has(line)&&anchors.get(line)!==id)anchors.set(line,null);
    else anchors.set(line,id);
  }
  return function decorate(result,current){
    if(result.exit!==0||!result.output||Buffer.byteLength(result.output)>=8192)return result;
    const hits=new Set(result.output.split('\n').map(s=>anchors.get(literal(s))).filter(Boolean));
    const valid=id=>allowed(id)&&Object.hasOwn(current,id)&&current[id]===initial[id];
    for(const id of hits)if(pages.includes(id)&&valid(id))seen.add(id);
    for(const id of hits){
      if(pages.includes(id)||!valid(id))continue;
      for(const {id:page,distance} of index.impact(id)){
        if(distance!==1||!pages.includes(page)||seen.has(page)||!valid(page))continue;
        seen.add(page);
        return {...result,environment:{related:page}};
      }
    }
    return result;
  };
}
