// Resolve once from explicit project grants. Neither a test log nor Markdown
// can choose files to open or commands to execute. The only rendered claim
// in this pilot is a reviewed literal, not a quotation derived from the log.
import {catalog} from '../evidence.mjs';
export const page='knowledge/understanding/inbox-retries.md';
export const testFile='internal/inbox/retry_window_test.go';
export const source='internal/inbox/inbox.go';
export const claim='Manager checks the last 128 accepted IDs in this inbox.';
export function finding(create,files,allowed){
  const entry=catalog.find(e=>e.page===page);
  if(!entry?.checks.includes(testFile)||!entry.tests.includes('TestInboxRetryWindow')||
    ![page,testFile,source].every(id=>allowed(id)&&typeof files[id]==='string'))return '';
  const markdown=files[page];
  if(!markdown.includes('TestInboxRetryWindow')||!files[testFile].includes('func TestInboxRetryWindow('))return '';
  const index=create([{id:page,markdown},{id:testFile,paragraphs:['TestInboxRetryWindow']}]);
  if(!index.impact(testFile).some(r=>r.id===page&&r.distance===1))return '';
  const lines=markdown.split('\n');
  const at=lines.findIndex((s,i)=>`${s} ${lines[i+1]}`.includes(claim));
  if(at<0)return '';
  return `\n[Environment · unverified lead] Output reports TestInboxRetryWindow failed.\n${page}:${at+1} — “${claim}”`;
}
