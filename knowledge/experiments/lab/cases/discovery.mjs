// Can an unfamiliar author reach a returning reader through shared evidence?
import {perceive} from '../perception.mjs';

export default async function ({edda, input, hash, check, metric, note}) {
  input('knowledge/experiments/lab/perception.mjs');
  const create = await edda();
  const actor = 'steward.md';
  const original = {[actor]:'I care about [login](driver.go).', 'driver.go':'profile selected', 'other.go':'theme'};
  const before = perceive(create,hash,actor,original).state;
  // Fixed content labels. One peripheral note cites the same code; another
  // relevant one has no link. No reader-side knowledge of the writers' IDs.
  const arrivals = {
    'comparison.md': 'Explicit and implicit [profiles](driver.go) gave different login results.',
    'format.md': 'Only indentation changed in [this source](driver.go).',
    'new.md': 'The login failed when I set the default profile.',
    'theme.md': 'A new [theme](other.go).',
  };
  const relevant = new Set(['comparison.md','new.md']);
  const after = {...original, ...arrivals};
  const {changes, signals} = perceive(create,hash,actor,after,before);
  const graph = create(Object.entries(after).map(([id,markdown]) => ({id,markdown})));
  const linked = new Set(graph.references(actor).filter(r => r.status === 'present').map(r => r.id));
  const leads = changes.filter(c => !c.linked && graph.references(c.id).some(r => linked.has(r.id)));
  note('Synthetic fixture. Co-citation is a lead, not a claim of relevance.');
  metric('new notes', changes.length);
  metric('relevant notes', relevant.size);
  metric('direct signals', signals.length);
  metric('co-citation leads', leads.length);
  metric('relevant leads', leads.filter(c => relevant.has(c.id)).length);
  metric('unrelated leads', leads.filter(c => !relevant.has(c.id)).length);
  check('Reader never named the arrivals', signals, []);
  check('Shared evidence retrieves both a finding and a false lead', leads.map(c => c.id), ['comparison.md','format.md']);
  check('The note without a link remains unseen', !leads.some(c => c.id === 'new.md'));
}
