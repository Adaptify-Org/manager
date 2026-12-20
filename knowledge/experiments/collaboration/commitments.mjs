// A trusted in-memory arbiter, NOT a Y.Map. Two offline replicas cannot
// independently promise exclusive ownership of the same field.
import { actors, base, bulletins, score } from './awareness.mjs';
import assert from 'node:assert/strict';

// A lease token belongs to this attempt, not to an actor's display name.
export function board() {
  const held = new Map(), completed = new Map();
  function release(lease) {
    if (!lease || held.get(lease.section) !== lease) return false;
    return held.delete(lease.section);
  }
  function disconnect(worker) {
    for (const lease of held.values()) if (lease.worker === worker) release(lease);
  }
  function claim(worker, section) {
    assert(Object.hasOwn(base,section));
    if (completed.has(section)) return null;
    const current = held.get(section);
    if (current) return current.worker === worker ? current : null;
    const lease = Object.freeze({worker,section});
    held.set(section,lease);
    return lease;
  }
  function owners() {
    return Object.fromEntries([...held].map(([key,l])=>[key,l.worker.name]));
  }
  function confirm(lease, edit, applied) {
    if (!lease || held.get(edit.section) !== lease || applied[edit.section] !== String(edit.days)) return false;
    const source = checkEvidence(lease.worker,edit);
    if (!source) return false;
    completed.set(edit.section, {actor:lease.worker.name,days:edit.days,revision:2,source,quote:edit.evidence});
    release(lease);
    return true;
  }
  return {claim, release, disconnect, owners, confirm, receipts:()=>Object.fromEntries(completed)};
}

// Evidence is matched to the actor's actual fixture, not the scorer's answer key.
export function checkEvidence(worker, {section, days, evidence}) {
  if (!Object.hasOwn(base,section) || !Number.isSafeInteger(days) || days < 1 || typeof evidence !== 'string') return;
  const fact = `${section} is now ${days} days`;
  if (worker.bulletin.includes(evidence) && evidence.toLowerCase().includes(fact)) return worker.source;
}

export function allocate(requests, order) {
  const host = board();
  const workers = actors.map((name,i)=>({name,source:`bulletin-${i+1}`,bulletin:bulletins[i]}));
  const leases = workers.map(()=>new Map());
  for (const i of order) {
    for (const key of requests[i].claims) {
      const lease = host.claim(workers[i],key);
      if (lease) leases[i].set(key,lease);
    }
  }
  const owners = host.owners();
  const prompts = actors.map((_,i)=>`You requested: ${JSON.stringify(requests[i].claims)}. Active owners: ${JSON.stringify(owners)}. All other sections are open.`);
  function submit(answers, arrival) {
    const accepted = [[],[]], refused = [], released = [];
    for (const i of arrival) {
      const worker = workers[i];
      for (const key of answers[i].release) {
        if (host.release(leases[i].get(key))) released.push(key);
        else refused.push({actor:worker.name,section:key,reason:'not owner'});
      }
      for (const edit of answers[i].edits) {
        let reason;
        if (!checkEvidence(worker,edit)) reason = 'missing or incorrect evidence';
        else if (answers[i].release.includes(edit.section)) reason = 'also released';
        else if (accepted[i].some(e => e.section === edit.section)) reason = 'duplicate proposal';
        else {
          const lease = host.claim(worker,edit.section);
          if (lease) {
            leases[i].set(edit.section,lease);
            accepted[i].push(edit);
          } else reason = 'claimed by peer';
        }
        if (reason) refused.push({actor:worker.name,section:edit.section,reason});
      }
    }
    const merged = score(accepted,true,arrival);
    for (const i of arrival) {
      for (const edit of accepted[i]) {
        const lease = leases[i].get(edit.section);
        assert(host.confirm(lease,edit,merged.result),'Never attest a failed edit');
      }
    }
    const abandoned = host.owners();
    workers.forEach(host.disconnect);
    return {merged,refused,released,abandoned,receipts:host.receipts()};
  }
  return {owners,prompts,submit};
}
