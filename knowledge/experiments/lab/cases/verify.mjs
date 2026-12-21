// Verify the four public Board and inbox notes against the current checkout, offline.
import {execFileSync} from 'node:child_process';

import {catalog, inputsFor} from '../evidence.mjs';

export default function ({input,check,metric,note}) {
  const tests=catalog.flatMap(entry=>entry.tests);
  for(const id of new Set(catalog.flatMap(inputsFor))) input(id);
  const args=['test','-json','-count=1','-mod=readonly','-run',`^(${tests.join('|')})$`,'./internal/board','./internal/inbox'];
  let output;
  try {
    output=execFileSync('go',args,{encoding:'utf8',timeout:60000,env:{PATH:process.env.PATH,HOME:process.env.HOME,
      GOPROXY:'off',GOWORK:'off',GOENV:'off',GOTOOLCHAIN:'local'}});
  } catch(e) {
    if (!e.stdout) throw e;
    output=e.stdout;
    check('Go test exited successfully',e.status,0);
  }
  const passed=new Set();
  for(const line of output.trim().split('\n')) {
    const {Package,Test,Action}=JSON.parse(line);
    if (Action==='pass' && Test) passed.add(`${Package}/${Test}`);
  }
  for(const {page,pkg,sources,tests:names} of catalog) {
    const text=input(page);
    // Manager's development scope map uses literal Related: paths, not Markdown links.
    const links=new Set(text.split('\n').filter(line=>/^Related:[ \t]/.test(line))
      .flatMap(line=>line.trim().split(/\s+/).slice(1)));
    check(`Scope map links: ${page}`,sources.filter(path=>!links.has(path)),[]);
    const missing=names.filter(name=>!passed.has(`manager/internal/${pkg}/${name}`)||!text.includes(name));
    check(page,missing,[]);
    note(`${missing.length?'CHECK':'PASS'} ${page} · ${names.join(', ')}`);
  }
  metric('named tests passed',tests.filter(name=>[...passed].some(k=>k.endsWith('/'+name))).length);
}
