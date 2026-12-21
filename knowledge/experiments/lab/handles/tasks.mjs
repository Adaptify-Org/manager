// Six independent projects. The peer produces the shared intervening save.
const shared={'queue.json':'{\n  "delivery": { "batch": 24, "delay": 90 },\n  "archive": { "batch": 16, "delay": 3600 }\n}\n'};
export const peer={task:'In queue.json, increase the delivery delay to 120 seconds. Preserve the other settings.',files:shared,order:'A'};
const routes=Object.fromEntries(Array.from({length:360},(_,i)=>['zone-'+String(i+1).padStart(3,'0'),{ttl:60+(i%4)*30,replicas:i%3+1}]));
export const tasks={
  small:{order:'ABC',task:'In backoff.js, change the normal retry delay to 15 seconds. Leave other delays as they are.',files:{
    'backoff.js':'// Delays are in milliseconds. Slow retries wait one minute.\nexport const delays = { fast: 500, normal: 5000, slow: 120000 };\n',
    'worker.js':"import { delays } from './backoff.js';\nexport const due = (start, name) => start + delays[name];\n",
    'knowledge/retries.md':'# Retries\n\nThe slow mode in [backoff](../backoff.js) waits 120 seconds; fast mode waits half a second.\n'}},
  large:{order:'BCA',task:'In routes.json, change the replica count for zone-287 to 5. Keep every other value intact.',files:{
    'routes.json':JSON.stringify(routes,null,2)+'\n','knowledge/routing.md':'# Routing\n\nReplica counts in [routes](../routes.json) range from one to five. TTLs use seconds.\n'}},
  rename:{order:'CAB',task:'Rename the exported function enqueueNow to dispatchNow in src/send.js and update its JavaScript callers and tests. Preserve behavior and unrelated names.',files:{
    'src/send.js':'export function enqueueNow(queue, value) { return queue.push(value); }\nexport const enqueueNowCount = 0;\n',
    'src/job.js':"import { enqueueNow } from './send.js';\nexport const run = (queue, id) => enqueueNow(queue, id);\n",
    'tests/job.test.js':"import { enqueueNow } from '../src/send.js';\nimport assert from 'node:assert/strict';\nassert.equal(enqueueNow([], 'x'), 1);\n",
    'knowledge/names.md':'# Metrics\n\n`enqueueNowCount` in [send](../src/send.js) is a legacy metric. Do not infer the function name from the counter.\n'}},
  labels:{order:'ACB',task:'Add a `deferred` state to labels.js. Its UI label should be `Later`. Match the existing display convention.',files:{
    'labels.js':'// State to display text; these values are shown literally.\nexport const labels = {\n  "pending": "Waiting",\n  "accepted": "Accepted",\n  "archived": "Archived"\n};\n',
    'knowledge/status.md':'# UI text\n\nUse short, sentence-case labels. Avoid punctuation.\n\nThe current UI renders `pending` as `Queued` in [labels](../labels.js).\n',
    'ui.test.js':"import { labels } from './labels.js';\nimport assert from 'node:assert/strict';\nassert.equal(labels.pending, 'Waiting');\nassert.equal(labels.archived, 'Archived');\n"}},
  newsite:{order:'CBA',task:'Enable the trial tenant in gateways.json for the North Wharf site. Use its assigned cluster and retry budget, following the other tenant entries.',files:{
    'gateways.json':'{\n  "cove": {"cluster": "west-2", "retries": 3},\n  "marsh": {"cluster": "north-1", "retries": 4}\n}\n',
    'knowledge/map.md':'# Active tenant allocations\n\nFor [gateways](../gateways.json), North Wharf has cluster `east-3` and an approved retry budget of 2. Use tenant keys, not site names.\n',
    'knowledge/archive.md':'# Superseded: deployment planning\n\nThe old proposal for North Wharf was north-1 with four retries. This is not the active allocation.\n',
    'lib/connect.js':'export const lookup = (table, tenant) => table[tenant];\n'}},
  race:{order:'BAC',task:'In queue.json, raise the delivery batch size to 32. Preserve the other settings.',files:shared},
};
