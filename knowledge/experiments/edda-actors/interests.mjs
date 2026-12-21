// A read-only client. Its input is a host-selected snapshot, never a checkout.
// A search lead isn't an interest: require an actual path of references.
import {createHash} from 'node:crypto';
import {json} from 'node:stream/consumers';
import {pathToFileURL} from 'node:url';
const [, , api, ...starts] = process.argv;
const {createWorkspace} = await import(pathToFileURL(api));
const documents = await json(process.stdin);
const snapshot = Object.entries(documents).map(([id, text]) => ({
  id, revision: createHash('sha256').update(text).digest('hex'),
  ...(id.endsWith('.md') ? {markdown: text} : {paragraphs: [text]}),
}));
const workspace = createWorkspace(snapshot);
const readings = starts.map(source => {
  const target = workspace.read(source);
  if (!target) return {source, unavailable: true};
  const notes = workspace.impact(source)
    .filter(({id}) => id.startsWith('knowledge/actors/'))
    .map(note => ({...note, markdown: workspace.read(note.id).markdown}));
  return {source, revision: target.revision, notes};
});
console.log(JSON.stringify(readings));
