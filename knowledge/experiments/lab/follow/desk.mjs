// A single private snapshot per process. No generated path or free-form writes.
import {readFileSync} from 'node:fs';
import {createInterface} from 'node:readline';
import {pathToFileURL} from 'node:url';
import {desk} from '../../working-context/desk.mjs';
const [, , api, snapshot, mode] = process.argv;
const {createWorkspace} = await import(pathToFileURL(api));
const records=JSON.parse(readFileSync(snapshot,'utf8'));
const query=desk(createWorkspace,records);
const text={type:'string'};
const tool=(name,description,properties,required)=>({name,description,
  inputSchema:{type:'object',additionalProperties:false,properties,required},
  annotations:{readOnlyHint:name==='desk',destructiveHint:false,openWorldHint:false}});
const tools=[tool('desk','Find supplied project records by text, read a page or inspect impact by id.',
  {action:{type:'string',enum:['find','read','impact']},id:text,text},['action'])];
if(mode==='initial') tools.push(tool('follow','Optional: publish a question about a project record and receive a pointer on a later visit if new findings cite it. Public in this project. No worker starts. One source at most.',
  {id:{type:'string',enum:records.map(r=>r.id)},question:{type:'string',maxLength:320}},['id','question']));
let chosen=false;
for await(const line of createInterface({input:process.stdin})) {
  const {id,method,params}=JSON.parse(line);
  if(id===undefined) continue;
  const out={jsonrpc:'2.0',id};
  if(method==='initialize') out.result={protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:'project',version:'1'}};
  else if(method==='ping') out.result={};
  else if(method==='tools/list') out.result={tools};
  else if(method==='tools/call') {
    try {
      const a=params.arguments;
      let value;
      if(params.name==='desk' && ['find','read','impact'].includes(a.action)) value=query(a);
      else if(params.name==='follow' && mode==='initial' && !chosen && records.some(r=>r.id===a.id) &&
              typeof a.question==='string' && a.question.trim() && a.question.length<=320 && !/\p{C}/u.test(a.question)) {
        chosen=true;
        value={accepted:true,id:a.id,question:a.question};
      } else throw Error();
      out.result={content:[{type:'text',text:JSON.stringify(value)}]};
    } catch {out.result={isError:true,content:[{type:'text',text:'Invalid request'}]};}
  } else out.error={code:-32601,message:'Unknown method'};
  console.log(JSON.stringify(out));
}
