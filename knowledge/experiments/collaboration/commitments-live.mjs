// Six paid CLI invocations: one planning pair, two independent submission pairs.
import { pair } from './pilot-client.mjs';
import { allocate } from './commitments.mjs';

const planning = await pair('claim',['','']);
console.log(JSON.stringify(planning));
for (const order of [planning.order,planning.order.slice().reverse()]) {
  const round = allocate(planning.responses.map(r=>r.answer),order);
  const submit = await pair('submit',round.prompts);
  const outcome = round.submit(submit.responses.map(r=>r.answer),submit.order);
  console.log(JSON.stringify({order,owners:round.owners,submit,outcome}));
}
