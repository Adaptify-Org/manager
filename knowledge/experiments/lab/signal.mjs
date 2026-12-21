// One local, editable file. No classification, publication or task side effects.
import {closeSync, constants as fs, fstatSync, lstatSync, mkdirSync, openSync, readFileSync, writeSync} from 'node:fs';

const path = 'bin/lab/signals.md';
const limit = 1024 * 1024;

export function signals(text) {
  const append = text !== undefined;
  if (append && (!text.trim() || /[\p{Cc}\p{Zl}\p{Zp}]/u.test(text))) {
    throw Error('Use one line of text');
  }
  for (const dir of ['bin','bin/lab']) {
    if (append) {
      try { mkdirSync(dir, {mode:0o700}); }
      catch (e) { if (e.code !== 'EEXIST') throw e; }
    }
    const st = lstatSync(dir, {throwIfNoEntry:false});
    if (!st && !append) return [];
    if (!st?.isDirectory()) throw Error('Expected a local Lab directory');
  }
  const mode = append ? fs.O_RDWR | fs.O_APPEND | fs.O_CREAT : fs.O_RDONLY;
  let fd;
  try { fd = openSync(path, mode | fs.O_NOFOLLOW | fs.O_NONBLOCK, 0o600); }
  catch (e) { if (!append && e.code === 'ENOENT') return []; throw e; }
  try {
    const st = fstatSync(fd);
    if (!st.isFile() || st.nlink !== 1 || st.uid !== process.getuid() || (st.mode & 0o077)) {
      throw Error(`Use an owner-only regular file: ${path}`);
    }
    if (st.size > limit) throw Error(`Review ${path} (over 1 MiB)`);
    const before = readFileSync(fd,'utf8');
    if (!append) return before.split(/\r?\n/).filter(s=>s.trim()).map(s=>s.replace(/[\p{Cc}\p{Cf}]/gu,' '));
    const line = Buffer.from((before && !before.endsWith('\n') ? '\n' : '')+text.trim()+'\n');
    if (st.size + line.length > limit) throw Error(`Review ${path} (1 MiB limit)`);
    if (writeSync(fd,line) !== line.length) throw Error(`Partial write; check ${path}`);
    return `Saved locally in ${path}`;
  } finally { closeSync(fd); }
}
