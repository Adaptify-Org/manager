// A checkpoint stores identities, not a second copy of the conversation or code.
// Links are resolved ONLY within the caller's authorized snapshot.
export function perceive(createWorkspace, hash, actor, documents, previous) {
  if (!Object.hasOwn(documents, actor)) throw Error('Missing Actor note; checkpoint not advanced');
  const records = Object.entries(documents).map(([id, text]) => ({
    id, revision: hash(text), ...(id.endsWith('.md') ? {markdown:text} : {paragraphs:[text]}),
  }));
  const graph = createWorkspace(records);
  const state = {actor, sources:{}};
  if (previous && previous.actor !== actor) throw Error('Checkpoint belongs to another Actor');
  for (const {id, revision} of records) {
    if (id === actor) continue;
    const path = graph.impact(id).find(row => row.id === actor);
    state.sources[id] = {revision, distance:path?.distance ?? null};
  }
  const changes = [];
  if (previous) {
    const ids = new Set([...Object.keys(previous.sources), ...Object.keys(state.sources)]);
    for (const id of ids) {
      const before = previous.sources[id], after = state.sources[id];
      let kind;
      if (!after) kind = 'unavailable';
      else if (!before) kind = 'appeared';
      else if (before.revision !== after.revision) kind = 'changed';
      else if (before.distance === null && after.distance !== null) kind = 'new link';
      else if (before.distance !== null && after.distance === null) kind = 'link lost';
      else continue;
      // A lost link or missing source matters even though today's graph no longer reaches it.
      changes.push({id, kind, before:before?.revision, after:after?.revision,
        linked:before?.distance != null || after?.distance != null});
    }
  }
  return {state, changes, signals:changes.filter(c => c.linked)};
}
