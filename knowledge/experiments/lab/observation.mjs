// A convenience for the same plain Markdown a contributor can edit directly.
// No task, status, inferred author, chat capture, or separate mark store.
import {closeSync,constants as fs,fstatSync,openSync,readFileSync,writeSync} from 'node:fs';
import {catalog,observationPrefix} from './evidence.mjs';

export function observe({read,page,text}) {
  const id=page?.replace(/^\.\//,'');
  if (!catalog.some(e=>e.page===id)) throw Error('Choose an existing shared subject page from ./lab find');
  if (!text?.trim() || text.length>320 || /[\p{Cc}\p{Cf}]/u.test(text)) {
    throw Error('Use one printable project observation, up to 320 characters');
  }
  // The helper publishes plain text. Richer links belong in a deliberate page edit.
  if (/[<>]|!\[|\]\s*[([]/.test(text)) throw Error('Use plain text without markup links or HTML');
  const line=observationPrefix+text.trim();
  const before=read(id); // existing regular file, bounded, no linked path components
  const fd=openSync(id,fs.O_RDWR|fs.O_APPEND|fs.O_NOFOLLOW|fs.O_NONBLOCK);
  try {
    const st=fstatSync(fd);
    if (!st.isFile() || st.nlink!==1 || st.size!==Buffer.byteLength(before) ||
        !readFileSync(fd).equals(Buffer.from(before))) throw Error('Unsafe or changed page; review it before editing');
    if (before.split(/\r?\n/).includes(line)) return `Already present: ${id}`;
    const addition=Buffer.from(`${before.endsWith('\n')?'':'\n'}\n${line}\n`);
    if (st.size+addition.length>1024*1024) throw Error('Observation would exceed the page size limit');
    if (writeSync(fd,addition)!==addition.length) throw Error('Partial write; inspect the page');
    return `Added project-visible observation to ${id}`;
  } finally { closeSync(fd); }
}
