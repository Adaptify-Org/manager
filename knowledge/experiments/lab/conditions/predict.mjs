// No output from the Go selector is passed to the predictors.
export function predict({entries, watch, manual}, effective) {
  const waiting = entries.filter(e => !e.owned);
  const meta = e => effective || !e.submitted ? e.effective : e.submitted;
  const matches = e => !watch.topic || e.topic === watch.topic;
  const batch = waiting.filter(e => matches(e) && !meta(e).urgent);
  const due = (watch.count > 0 && batch.length >= watch.count) ||
    (watch.after_seconds > 0 && batch.some(e => meta(e).age >= watch.after_seconds * 1e9));
  const ready = waiting.filter(e => meta(e).urgent || (matches(e) && due));
  return {ready:ready.length, ids:(manual ? waiting : ready).map(e => e.id)};
}
