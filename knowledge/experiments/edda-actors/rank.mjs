import {json} from 'node:stream/consumers';
import {pathToFileURL} from 'node:url';
import assert from 'node:assert/strict';

const {createWorkspace} = await import(pathToFileURL(process.argv[2]));
const {docs, queries} = await json(process.stdin);
const workspace = createWorkspace(docs.map((paragraphs, i) => ({
  id: `d${i}`, paragraphs, references: [],
})));
assert.equal(workspace.metrics().references, 0);
const ranks = queries.map(q => workspace.find(q).map(hit => Number(hit.id.slice(1))));
console.log(JSON.stringify(ranks));
