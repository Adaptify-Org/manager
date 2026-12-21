// Trial transport only. Requires a disposable container configured by the host.
// Never run archived commands on replay. No project bind mounts.
import {execFileSync} from 'node:child_process';
import {readFileSync,appendFileSync} from 'node:fs';
import {createInterface} from 'node:readline';
import {pathToFileURL} from 'node:url';
import {createHash} from 'node:crypto';
import {environment} from '../objects/store.mjs';
import {tasks,peer} from './tasks.mjs';
import {tools} from './tools.mjs';
export const hash=s=>createHash('sha256').update(s).digest('hex');
const valid=id=>typeof id==='string'&&id.length<=200&&id.split('/').every(p=>/^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$/.test(p));
function desk({topic,arm,container,transport,intervene},create){
  if(!/^manager-handles-[a-f0-9]{16}$/.test(container))throw Error('Missing lab container');
  const initial=(topic==='peer'?peer:tasks[topic]).files;
  const grants=tools(arm);
  const project=environment(create,initial,()=>true),client=project.attach('reader');
  const run=(script,input='',args=[])=>execFileSync('docker',['exec','-i',container,'/bin/bash','-c',script,'lab',...args],{input,encoding:'utf8',timeout:8500,maxBuffer:4*1024*1024,stdio:['pipe','pipe','pipe']});
  function put(id,text){
    if(!valid(id))throw Error('Invalid ID');
    run('mkdir -p "$(dirname "$1")" && cat >"$1"',text,[id]);
  }
  function snapshot(){
    const data=run('find . -type f -print0 | while IFS= read -r -d "" f; do printf "%s\\0" "${f#./}"; base64 -w0 -- "$f"; printf "\\0"; done').split('\0');
    const files=Object.create(null);
    for(let i=0;i<data.length-1;i+=2)files[data[i]]=Buffer.from(data[i+1],'base64').toString('utf8');
    return files;
  }
  let files={...initial},injected=false;
  for(const [id,text] of Object.entries(initial))put(id,text);
  function log(row){appendFileSync(transport,JSON.stringify(row)+'\n');}
  log({ready:true,tools:grants.map(t=>t.name)});
  let synchronized=true;
  function act(name,args){
    const {id}=args;
    if(!grants.some(t=>t.name===name))return {error:'unavailable'};
    if(name==='bash'){
      if(!args.command||typeof args.command!=='string'||args.command.length>32768)return {error:'invalid command'};
      const raw=run('timeout -k 1 5 /bin/bash -c "$1" 2>&1 | { head -c 8192; cat >/dev/null; }; printf "\\0%s" "${PIPESTATUS[0]}"','',[args.command]);
      const at=raw.lastIndexOf('\0');
      const current=snapshot();
      for(const path of Object.keys(initial)){
        if(!Object.hasOwn(current,path))synchronized=false;
        else if(current[path]!==files[path])project.external(path,current[path]);
      }
      files=current;
      return {output:raw.slice(0,at),exit:Number(raw.slice(at+1))};
    }
    if(!valid(id)||!synchronized)return {error:'unavailable: use bash'};
    if(name==='read'){
      if(!Object.hasOwn(files,id))return {error:'not found'};
      const r=client.read({...args,context:arm==='C'&&args.context!==false});
      if(arm==='B')delete r.revision;
      return r;
    }
    if(arm==='C'){
      const r=client.write(args);
      if(r.changed){
        const reader=project.attach('transport');
        let text='',start=1;
        do {
          const part=reader.read({id,start,context:false});
          if(part.error)throw Error('Unable to materialize update');
          text+=part.text;start=part.next;
        } while(start);
        put(id,text);files[id]=text;
      }
      return r;
    }
    const {create,replace,edits}=args;
    if([create,replace,edits].filter(x=>x!==undefined).length!==1)return {error:'choose one operation'};
    if((create!==undefined)===Object.hasOwn(files,id))return {error:'unexpected file existence'};
    let next=create??replace;
    if(edits!==undefined){
      if(!Array.isArray(edits)||!edits.length||edits.length>16)return {error:'invalid edits'};
      const spans=[];
      for(const e of edits){
        if(!e?.old||typeof e.old!=='string'||typeof e.new!=='string')return {error:'invalid edit'};
        const index=files[id].indexOf(e.old);
        if(index<0)return {error:'not found'};
        if(files[id].indexOf(e.old,index+1)>=0)return {error:'ambiguous: include more context'};
        spans.push({...e,index});
      }
      next=files[id];let end=next.length;
      for(const {old,new:value,index} of spans.sort((a,b)=>b.index-a.index)){
        if(index+old.length>end)return {error:'overlapping edits'};
        next=next.slice(0,index)+value+next.slice(index+old.length);end=index;
      }
    }
    if(typeof next!=='string'||Buffer.byteLength(next)>1024*1024)return {error:'invalid text'};
    const changed=next!==files[id];
    if(changed){
      if(create!==undefined)client.write({id,create});else project.external(id,next);
      put(id,next);files[id]=next;
    }
    return {id,changed};
  }
  function call(name,args){
    const before={...files};
    const result=act(name,args);
    const shown=result.output??result.text??'';
    let peerSave=false;
    const file='queue.json';
    if(topic==='race'&&!injected&&files[file]===initial[file]&&shown.includes('"delay": 90')){
      files[file]=intervene;put(file,intervene);project.external(file,intervene);peerSave=injected=true;
    }
    const edits=Object.fromEntries([...new Set([...Object.keys(before),...Object.keys(files)])].filter(k=>before[k]!==files[k]).map(k=>[k,files[k]??null]));
    log({name,args,result,peerSave,edits});
    return {isError:!!(result.error||result.exit),content:[{type:'text',text:JSON.stringify(result)}]};
  }
  return {call,grants};
}
if(process.argv[1]&&pathToFileURL(process.argv[1]).href===import.meta.url){
  const config=JSON.parse(readFileSync(process.argv[2],'utf8'));
  const {createWorkspace}=await import(pathToFileURL(config.edda));
  const {call,grants}=desk(config,createWorkspace);
  for await(const line of createInterface({input:process.stdin})){
    const {id,method,params}=JSON.parse(line);
    if(id===undefined)continue;
    const reply={jsonrpc:'2.0',id};
    if(method==='initialize')reply.result={protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:'project',version:'1'}};
    else if(method==='ping')reply.result={};
    else if(method==='tools/list')reply.result={tools:grants};
    else if(method==='tools/call')reply.result=call(params.name,params.arguments??{});
    else reply.error={code:-32601,message:'unknown method'};
    console.log(JSON.stringify(reply));
  }
}
