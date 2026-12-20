// Isolated in-memory MCP project. No file or command tool; only existing fixture keys.
import {readFileSync} from 'node:fs';
import {createInterface} from 'node:readline';
const files=JSON.parse(readFileSync(process.argv[2],'utf8'));
const string={type:'string'};
function tool(name,description,properties) {
  return {name,description,inputSchema:{type:'object',properties,required:Object.keys(properties),additionalProperties:false},
    annotations:{readOnlyHint:name!=='edit',destructiveHint:false,openWorldHint:false}};
}
const tools=[tool('list','List the project files.',{}),tool('read','Read a project file.',{path:string}),
  tool('edit','Replace exactly one occurrence of old_text in a project file. Returns the updated file.',{path:string,old_text:string,new_text:string})];
function act(name,{path,old_text:old,new_text:next}) {
  if(name==='list') return Object.keys(files).join('\n');
  if(typeof path!=='string'||!Object.hasOwn(files,path))throw Error('Unknown file');
  if(name==='read')return files[path];
  if(name!=='edit'||typeof old!=='string'||!old||typeof next!=='string'||next.length>4096)throw Error('Invalid edit');
  const halves=files[path].split(old);
  if(halves.length!==2)throw Error('Expected exactly one occurrence');
  const edited=halves[0]+next+halves[1];
  if(edited.length>8192)throw Error('Too large');
  files[path]=edited;
  return edited;
}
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
