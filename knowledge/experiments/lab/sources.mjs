import {catalog} from './evidence.mjs';
// Shared by the checkpoint and its read-only preview. Never traverse a link to read a file.
export const actor = 'knowledge/actors/steward.md';
const goldfish = 'knowledge/experiments/goldfish/';
export const ids = [goldfish+'bash-context-opus-preflight.md', goldfish+'claude-profile-observation.md',
  goldfish+'bash-context-opus.md', 'knowledge/experiments/lab/report.md',
  'internal/driver/native.go', 'internal/direct/claude.go',
  'knowledge/experiments/attention-trial/README.md', 'internal/direct/history_test.go',
  ...catalog.map(entry=>entry.page)];
