// Single trusted host. No planning barrier. The callback fixes the writer identity.
import { actors, base, bulletins, score } from './awareness.mjs';
import { board, checkEvidence } from './commitments.mjs';

export function room() {
  const host = board();
  const workers = actors.map((name,i) => ({name,source:`bulletin-${i+1}`,bulletin:bulletins[i]}));
  const edits = [[],[]], leases = [new Map(),new Map()], log = [];
  const snapshot = () => ({owners:host.owners(),completed:host.receipts()});
  function apply(i, {action,section,days,evidence}) {
    const worker = workers[i];
    if (!worker || !Object.hasOwn(base,section)) return 'invalid';
    if (action === 'release') return host.release(leases[i].get(section)) ? 'released' : 'not owner';
    const done = host.receipts()[section];
    if (done) {
      if (action === 'complete' && done.days !== days) return 'conflict: review required';
      return 'already completed';
    }
    const edit = {section,days,evidence};
    if (action === 'complete' && !checkEvidence(worker,edit)) return 'invalid evidence';
    if (!['claim','complete'].includes(action)) return 'invalid';
    const lease = host.claim(worker,section);
    if (!lease) return 'owned by peer';
    leases[i].set(section,lease);
    if (action==='claim') return 'claimed';
    edits[i].push(edit);
    // Check actual section text, not the fixture's hidden correctness score.
    if (!host.confirm(lease,edit,score(edits,true).result)) throw Error('unverified change');
    return 'completed';
  }
  function call(i, actions) {
    if (!workers[i] || !Array.isArray(actions) || actions.length>8 || actions.some(a=>!a || typeof a!=='object')) throw Error('invalid request');
    const results = actions.map(a=>apply(i,a));
    log.push({i,actions,results});
    return {results,...snapshot()};
  }
  function leave(i) {
    host.disconnect(workers[i]); workers[i]=null;
    log.push({i,leave:true});
  }
  return {call,leave,log,snapshot,result:()=>score(edits,true)};
}
