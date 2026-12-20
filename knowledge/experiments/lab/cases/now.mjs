// Real checkout: compare approved project sources with the last successful visit.
import {actor, ids} from '../sources.mjs';
import {perceive} from '../perception.mjs';

export default async function ({edda, input, hash, previous, check, metric, note}) {
  input('knowledge/experiments/lab/perception.mjs');
  input('knowledge/experiments/lab/sources.mjs');
  input('knowledge/experiments/lab/evidence.mjs');
  const docs = {[actor]:input(actor)};
  for (const id of ids) {
    try { docs[id] = input(id); }
    catch (e) { if (e.code !== 'ENOENT') throw e; }
  }
  const create = await edda();
  const {state, changes, signals} = perceive(create, hash, actor, docs, previous);
  check('At least one linked source is readable', Object.values(state.sources).some(s => s.distance !== null));
  check('Unchanged replay is silent', perceive(create, hash, actor, docs, state).changes, []);
  note(!previous ? 'Baseline only; no earlier visit to compare.' : changes.length ? 'Since the last successful visit:' : 'No changes in the selected evidence.');
  for (const c of changes) note(`${c.linked ? 'Linked' : 'Unlinked'} · ${c.kind} · ${c.id}`);
  metric('selected sources', ids.length);
  metric('readable sources', Object.keys(state.sources).length);
  metric('linked sources', Object.values(state.sources).filter(s => s.distance !== null).length);
  metric('changes', changes.length);
  metric('linked signals', signals.length);
  return state;
}
