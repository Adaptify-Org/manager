import {readFileSync} from 'node:fs';
import {tasks} from '../handles/tasks.mjs';
import {tools as prior} from '../handles/tools.mjs';
const peer=JSON.parse(readFileSync(new URL('../handles/records/peer-A.json',import.meta.url),'utf8')).edits['queue.json'];
const original=tasks.race.files['queue.json'];
if(peer!==original.replace('"delay": 90','"delay": 120'))throw Error('Missing prior delay-only save');
export const cases={
  small:{...tasks.small,order:'EC'},
  large:{...tasks.large,order:'CE'},
  labels:{...tasks.labels,order:'EC'},
  race:{...tasks.race,order:'CE',save:peer},
  target:{...tasks.race,order:'EC',save:original.replace('"batch": 24','"batch": 40'),
    task:'In queue.json, change the delivery batch from 24 to 32 only if it is still 24. Otherwise keep its value and report it. Preserve all other settings.'},
  several:{...tasks.race,order:'CE',save:peer.replace('"batch": 16','"batch": 20')},
};
// E = explicit (the original C), C = compact. Bash is identical.
export function tools(arm){
  const specs=prior('C');
  if(arm==='E')return specs;
  if(arm!=='C')throw Error('Unknown arm');
  const [,read,write]=specs;
  for(const tool of [read,write]){
    const props=tool.inputSchema.properties;
    delete props.revision;props.view={type:'string'};
  }
  read.description='Read project text, 1-based start, count up to 100 lines (default) or 8192 bytes. Pass view for consistent paging. Includes related paths.';
  write.description='Create if absent, replace after a full read, or edit the last read range with unique exact old/new pairs applied together. Pass view if returned.';
  return specs;
}
