// A source-level link is a navigation hint, not proof the test verifies the claim.
import {json} from 'node:stream/consumers';
import {pathToFileURL} from 'node:url';
const {createWorkspace} = await import(pathToFileURL(process.argv[2]));
const records = Object.entries(await json(process.stdin)).map(([id, record]) => ({id, ...record}));
const index = createWorkspace(records);
const cards = [];
for (const {id, markdown, revision} of records) {
  if (!id.endsWith('.md')) continue;
  const tests = index.references(id).filter(r => r.status === 'present' && r.id.endsWith('_test.go'));
  if (tests.length !== 1) continue;
  const target = index.read(tests[0].id);
  const signatures = [...target.markdown.matchAll(/^func Test\w+\(.*$/gm)];
  if (signatures.length !== 1) continue;
  const body = markdown.split(/\n\s*\n/).find(p => /^[A-Za-z]/.test(p.trim()));
  if (!body) continue;
  cards.push({source:id, revision, line: markdown.slice(0,markdown.indexOf(body)).split('\n').length,
    lines:body.split('\n').length, test:target.id, testRevision:target.revision,
    testLine:target.markdown.slice(0,signatures[0].index).split('\n').length});
}
console.log(JSON.stringify(cards));
