// One reader's authorized current snapshot. The host supplies opt-in anchors,
// never derives permission or subscription from mentions or search results.
export function route(work, previous, anchors, hash) {
  const messages = new Map();
  for (const anchor of new Set(anchors)) {
    if (!work.read(anchor)) continue;
    for (const {id,revision,distance} of work.impact(anchor)) {
      if (distance!==1 || !id.startsWith('knowledge/understanding/') || !id.endsWith('.md')) continue;
      if (!revision || previous.read(id)?.revision===revision) continue;
      const key = hash(id);
      messages.set(key, {key, id:hash(JSON.stringify([id,revision])), topic:'knowledge', mode:'later',
        message:JSON.stringify({id,revision})});
    }
  }
  return [...messages.values()];
}
