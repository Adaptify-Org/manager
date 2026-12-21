// Offline: did an optional Edda search expose the new note and replace a source read?
import {isDeepStrictEqual} from 'node:util';

export default function ({input,hash,check,metric,note}) {
  const dir='knowledge/experiments/lab/encounter/';
  input(dir+'protocol.md');
  const key=JSON.parse(input('knowledge/experiments/lab/transfer/key.json'));
  const prompt=hash(input(dir+'prompt.txt'));
  const code='internal/inbox/inbox.go', page='knowledge/understanding/inbox.md';
  const arms=[0,1].map(i=>JSON.parse(input(dir+`arm${i}.json`)));
  check('Same model and instructions',arms[0].model===arms[1].model && arms[0].instructions===arms[1].instructions);
  check('Same base documents plus only the frozen subject note',arms[1].documents,
    {...arms[0].documents,[page]:'a749edd4cfdc45787fbf2f9b5f0e23318d90e84ae843fb005d1fa46476d64cad'});
  check('No note in baseline',!Object.hasOwn(arms[0].documents,page));
  check('Go oracle has eight cases',Object.keys(key).join(''),'ABCDEFGH');
  for (const [i,r] of arms.entries()) {
    const label=i?'published':'baseline';
    check(label+' identical request',r.prompt,prompt);
    check(label+' successful process',r.exit,0);
    check(label+' only completed desk calls',r.calls.every(c=>c.tool==='desk' && c.status==='completed'));
    const misses=Object.keys(key).filter(k=>!isDeepStrictEqual(key[k],r.answers[k]));
    const reads=id=>r.calls.filter(c=>c.action==='read' && c.target===id && c.returned.includes(id)).length;
    const usage=r.usage;
    metric(label+' correct',8-misses.length);
    metric(label+' calls',r.calls.length);
    metric(label+' note in search',Number(r.calls.some(c=>c.action==='find' && c.returned.includes(page))));
    metric(label+' full note reads',reads(page));
    metric(label+' source reads',reads(code));
    metric(label+' uncached input',usage.input_tokens-usage.cached_input_tokens);
    metric(label+' output',usage.output_tokens);
    note(`${label} missed: ${misses.join(', ')||'none'}`);
  }
}
