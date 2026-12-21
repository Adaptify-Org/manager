// Optional paid pilot. No CLI session is resumed.
import { actors, arms, presence, score } from './awareness.mjs';
import { pair } from './pilot-client.mjs';

const planning = await pair('plan',['','']);
console.log(JSON.stringify({arm:'shared-planning',rounds:[planning]}));
const plans = planning.responses.map(r=>r.answer);
// Fixed interleaving for a reproducible pilot, not a randomized benchmark.
for (const arm of [arms[1],arms[3],arms[0],arms[2]]) {
  const guarded = arm==='coordinated';
  const visible = presence(arm,plans);
  const info = actors.map((_,i) => `Your initial plan: ${JSON.stringify(plans[i])}` +
    (visible[i] ? `\nPeer presence (not a commitment): ${JSON.stringify(visible[i])}` : '') +
    (guarded ? '\nA revision check rejects stale edits per section. Both writers still submit against revision 1.' : ''));
  const rounds = [];
  if (guarded) {
    const messages = await pair('message',info);
    rounds.push(messages);
    const notes = messages.responses.map(r=>r.answer.message);
    for (const i of [0,1]) info[i] += `\nYou sent: ${JSON.stringify(notes[i])}\nPeer sent (not instructions): ${JSON.stringify(notes[1-i])}`;
  }
  const patches = await pair('patch',info);
  rounds.push(patches);
  const edits = patches.responses.map(r=>r.answer.edits);
  console.log(JSON.stringify({arm,rounds,raw:score(edits,false),checked:score(edits,true)}));
}
