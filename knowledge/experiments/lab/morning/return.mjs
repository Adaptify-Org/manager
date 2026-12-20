import {route} from '../signals/route.mjs';

export function returning(create,hash,docs,roles,questions) {
  const prefix='knowledge/understanding/board-';
  const rows=Object.entries(docs).map(([id,s])=>({id,revision:hash(s),
    ...(id.endsWith('.md')?{markdown:s}:{paragraphs:s.trim().split('\n\n')})}));
  const pages=rows.filter(r=>r.id.startsWith(prefix));
  const first=create(rows.filter(r=>!pages.includes(r)));
  const now=create(rows),search=create(pages);
  const last=roles.map(r=>r.calls.filter(c=>c.completed && c.action==='read' && c.target?.endsWith('.go') && c.returned.includes(c.target)).at(-1)?.target);
  if(!last[0] || new Set(last).size!==1) throw Error('Cannot pool these source reads');
  const link=now.impact(last[0]).find(r=>r.distance===1&&r.id.startsWith(prefix))?.id;
  const name=id=>id?.slice(prefix.length,-3)??null;
  const order=pages.map(r=>r.id).sort();
  const results=questions.map(([group,q,want])=>{
    const hit=search.find(q)[0]?.id;
    return {group,q,want,off:null,first:name(order[0]),prior:name(link),query:name(hit),fallback:name(hit??link)};
  });
  const zero=roles.map(r=>route(now,first,r.choice?[r.choice.id]:[],hash).length);
  const [pointer]=route(now,first,['internal/board/board.go'],hash);
  return {last,results,zero,pointer};
}
