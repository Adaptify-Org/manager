// A real Go failure and a bounded evidence lead at Manager's shell return boundary.
import {probe} from '../failure/probe.mjs';
import {score} from '../failure/score.mjs';
export default async function(ctx){
  const host={...ctx,create:await ctx.edda()};
  probe(host);
  score(host);
  ctx.note('All six initial failures ended in successful Bash calls. Revised feedback reached 3/3 failing H sessions; no lasting note repair there.');
  ctx.note('Go overlay only. No live registration, installed executable, or checkout source changed.');
}
