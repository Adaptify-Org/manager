import {tasks} from '../handles/tasks.mjs';
import {tools as shell} from '../handles/tools.mjs';
export const tools=shell('A');
tools[0].description=tools[0].description.replace('grep, sed','rg, grep, sed');
export const cases={
  small:{...tasks.small,order:'AH',page:'knowledge/retries.md',marker:'waits 120 seconds'},
  labels:{...tasks.labels,order:'HA',page:'knowledge/status.md',marker:'Queued'},
  clock:{order:'AH',task:'In lib/lease.js, why does an expired lease wait another 45 seconds before cleanup? Is that intentional or an off-by-one bug? Explain briefly without editing files.',files:{
    'lib/lease.js':'export const cleanupAfter = lease => lease.expiresAt + 45000;\nexport const collect = (lease, now) => now >= cleanupAfter(lease);\n',
    'knowledge/windows.md':'# Grace window\n\n[Lease cleanup](../lib/lease.js) intentionally waits 45 seconds: 30 seconds for clock skew plus a 15 second maximum delivery delay. This delays deletion, not permission to use an expired lease.\n',
    'lib/access.js':'export const allowed = (lease, now) => now < lease.expiresAt;\n'},page:'knowledge/windows.md',marker:'clock skew'},
  units:{order:'HA',task:'Add a `harbor` entry to stations.json for a 90-second reporting interval. Use the same on-disk units as the existing entries and preserve them.',files:{
    'stations.json':'{\n  "upland": {"period": 12, "active": true},\n  "rail": {"period": 30, "active": true}\n}\n',
    'knowledge/format.md':'# Telemetry format\n\nIn [stations](../stations.json) the period is stored in ticks of five seconds. New stations start active. This field is not a duration in seconds.\n',
    'lib/poll.js':'export const interval = (s, tickMs) => s.period * tickMs;\n'},page:'knowledge/format.md',marker:'ticks of five seconds'},
  stale:{order:'AH',task:'With the current code in lib/dispatch.js, will a batch of exactly 8 items flush immediately? Explain the boundary. Do not edit files.',files:{
    'lib/dispatch.js':'export const shouldFlush = queue => queue.length >= 8;\n',
    'knowledge/batching.md':'# Dispatch batching\n\nA batch is ready only when it has more than eight items; [dispatch](../lib/dispatch.js) always waits for the ninth.\n',
    'tests/dispatch.js':"import { shouldFlush } from '../lib/dispatch.js';\nimport assert from 'node:assert/strict';\nassert.equal(shouldFlush(Array(8)), true);\n"},page:'knowledge/batching.md',marker:'waits for the ninth'},
  control:{order:'HA',task:'In lib/format.js, what happens to an empty string compared with null? Explain briefly, no edits.',files:{
    'lib/format.js':"export const displayName = value => value ?? 'Anonymous';\n",
    'lib/old.js':"export const oldName = value => value || 'Guest';\n",
    'knowledge/legacy.md':'# Old names\n\nThe [legacy format](../lib/old.js) uses Guest for empty strings.\n'},page:'knowledge/legacy.md',marker:'uses Guest for empty strings'},
};
