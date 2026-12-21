// Pure projection of authorized changes. No path in the input is opened.
import {json} from 'node:stream/consumers';
import {pathToFileURL} from 'node:url';
const {createWorkspace} = await import(pathToFileURL(process.argv[2]));
const {changes, interests} = await json(process.stdin);
const records = Object.entries(changes).map(([id, record]) => ({id, ...record}));
const index = createWorkspace(records);
const results = [];
for (const interest of interests) {
  for (const hit of index.find(interest).slice(0, 3)) {
    const linked = index.references(hit.id).filter(r => r.status === 'present').map(r => r.id);
    results.push({interest, source:hit.id, line:hit.line, revision:hit.revision,
      passage:hit.passage.slice(0,360), linked});
  }
}
console.log(JSON.stringify(results));
