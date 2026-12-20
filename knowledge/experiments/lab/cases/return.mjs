// Controlled replay: what reaches a returning Steward, and what gets missed?
import {perceive} from '../perception.mjs';

export default async function ({edda, input, hash, check, metric, note}) {
  input('knowledge/experiments/lab/perception.mjs');
  const create = await edda();
  const actor = 'notes/steward.md';
  const read = (files, previous) => perceive(create, hash, actor, files, previous);
  const initial = {
    [actor]: 'Investigating [login readiness](preflight.md) and [profile checks](profile.md).',
    'notes/preflight.md': 'Not checked.', 'notes/profile.md': 'See [driver](../native.go).',
    'native.go': 'old profile handling', 'layout.go': 'old width', 'theme.go': 'blue',
    'notes/release.md': 'old release', 'notes/limits.md': 'rate limit',
  };
  const baseline = read(initial);
  check('First visit establishes a baseline', baseline.signals, []);
  const changed = {...initial, 'notes/preflight.md':'Profile explicitly set: signed out.',
    'native.go':'new profile handling', 'layout.go':'new width', 'theme.go':'green',
    'notes/release.md':'new release', 'notes/limits.md':'revised rate limit',
    'notes/other.md':'Login works only when the default profile is implicit.'};
  // Relevance is labeled by the fixture author, not inferred from links.
  const relevant = ['notes/preflight.md', 'native.go', 'notes/other.md'];
  const next = read(changed, baseline.state);
  const covered = next.signals.filter(row => relevant.includes(row.id));
  const misses = relevant.filter(id => !covered.some(c => c.id === id));
  note('Synthetic changes, no model. Unlinked relevant evidence is a measured miss.');
  metric('all changes', next.changes.length);
  metric('linked signals', next.signals.length);
  metric('relevant changes', relevant.length);
  metric('relevant surfaced', covered.length);
  metric('unrelated surfaced', next.signals.length - covered.length);
  note(`Missed: ${misses.join(', ') || 'none'}`);
  check('Every change accounted for', next.changes.length, 7);
  check('Direct and transitive paths', next.signals.map(c => c.id), relevant.slice(0,2));
  check('No repeated signal on unchanged return', read(changed, next.state).signals, []);
  // A separate, deliberately informed arm: the filename is known in advance.
  const anticipated = {...initial, [actor]: initial[actor]+' Also [expected note](other.md).'};
  const waiting = read(anticipated);
  const arrived = read({...changed, [actor]: anticipated[actor]}, waiting.state);
  check('Expected future source appears once', arrived.signals.map(c => c.id), relevant);
  metric('relevant surfaced with exact path known', arrived.signals.filter(c => relevant.includes(c.id)).length);
  check('Future source does not repeat', read({...changed, [actor]: anticipated[actor]}, arrived.state).signals, []);
  const revised = {...changed, [actor]: changed[actor]+' Also [other evidence](other.md).'};
  const update = read(revised, next.state);
  check('A new interest reveals an existing source', update.signals.map(c => [c.id,c.kind]), [['notes/other.md','new link']]);
  delete revised['notes/profile.md'];
  const missing = read(revised, update.state);
  check('Lost evidence and broken path', missing.signals.map(c => [c.id,c.kind]),
    [['notes/profile.md','unavailable'],['native.go','link lost']]);
  check('Missing evidence does not repeat forever', read(revised, missing.state).signals, []);
}
