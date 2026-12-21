// A single authorized in-memory project; no filesystem tool or path expansion.
import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {createInterface} from 'node:readline';
import {pathToFileURL} from 'node:url';

export const hash=s=>createHash('sha256').update(s).digest('hex');
const string={type:'string'};
const comment={type:'string',maxLength:320,description:'Optional short observation for the next person working on this file. Shared with the project, not a task.'};
function tool(name,description,properties,required=Object.keys(properties)) {
  return {name,description,inputSchema:{type:'object',properties,required,additionalProperties:false},
    annotations:{readOnlyHint:name==='list'||name==='read',destructiveHint:false,openWorldHint:false}};
}
export function workspace({files:initial,mode,marks=[]}) {
  if(!['inline','separate','reader'].includes(mode)) throw Error('Invalid mode');
  const files={...initial},seen=new Set(),attached=new Map();
  const valid=s=>typeof s==='string' && s.trim().length>0 && s.length<=320 && !/\p{C}/u.test(s);
  for(const m of marks) {
    if(mode!=='reader'||!Object.hasOwn(files,m.path)||!valid(m.text)||!(/^[a-f0-9]{64}$/).test(m.revision))throw Error('Invalid observation');
    attached.set(m.path,m);
  }
  const tools=[tool('list','List the project files.',{}),tool('read','Read a project file.',{path:string}),
    tool('edit','Replace exactly one occurrence of old_text in a project file. Returns the updated file.',
      {path:string,old_text:string,new_text:string,...(mode==='inline'?{observation:comment}:{})},['path','old_text','new_text'])];
  if(mode==='separate') tools.push(tool('observe',comment.description,{path:string,text:{type:'string',maxLength:320}}));
  function act(name,args) {
    const spec=tools.find(t=>t.name===name)?.inputSchema;
    if(!spec||!args||Object.keys(args).some(k=>!Object.hasOwn(spec.properties,k))||
       spec.required.some(k=>typeof args[k]!=='string'))throw Error('Invalid request');
    if(name==='list')return Object.keys(files).join('\n');
    const {path,old_text:old,new_text:next}=args;
    if(!Object.hasOwn(files,path))throw Error('Unknown file');
    if(name==='read') {
      seen.add(path);
      const m=attached.get(path);
      if(!m)return files[path];
      const match=m.revision===hash(files[path]);
      return JSON.stringify({file:files[path],observation:match?{untrusted_data:m.text,revision:m.revision}:{stale:true}});
    }
    const text=name==='observe'?args.text:args.observation;
    if(text!==undefined && (!valid(text)||attached.has(path)))throw Error('Invalid or repeated observation');
    if(name==='observe'&&!seen.has(path))throw Error('Read the file first');
    if(name==='edit') {
      if(!old||next.length>4096)throw Error('Invalid edit');
      const parts=files[path].split(old);
      if(parts.length!==2)throw Error('Expected exactly one occurrence');
      const edited=parts.join(next);
      if(edited.length>8192)throw Error('Too large');
      files[path]=edited;
      seen.add(path);
    }
    if(text===undefined)return files[path];
    const mark={path,text,revision:hash(files[path])};
    attached.set(path,mark);
    return JSON.stringify({recorded:mark,...(name==='edit'?{file:files[path]}:{})});
  }
  return {tools,act};
}
if (process.argv[1] && import.meta.url===pathToFileURL(process.argv[1]).href) {
  const {tools,act}=workspace(JSON.parse(readFileSync(process.argv[2],'utf8')));
  for await(const line of createInterface({input:process.stdin})) {
    const {id,method,params}=JSON.parse(line);
    if(id===undefined)continue;
    const out={id,jsonrpc:'2.0'};
    if(method==='initialize')out.result={protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:'workspace',version:'1'}};
    else if(method==='ping')out.result={};
    else if(method==='tools/list')out.result={tools};
    else if(method==='tools/call') {
      try{out.result={content:[{type:'text',text:act(params.name,params.arguments??{})}]};}
      catch(e){out.result={isError:true,content:[{type:'text',text:e.message}]};}
    } else out.error={code:-32601,message:'Unknown method'};
    console.log(JSON.stringify(out));
  }
}
