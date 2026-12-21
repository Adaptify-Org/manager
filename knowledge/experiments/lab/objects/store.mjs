// Lab only. One serialized owner; no filesystem paths are opened or commands executed.
import {createHash} from 'node:crypto';
const bytes=s=>Buffer.byteLength(s);
const digest=s=>createHash('sha256').update(s).digest('hex');
const idOK=id=>typeof id==='string' && id.length<=200 && id.split('/').every(p=>/^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$/.test(p));
const textOK=s=>typeof s==='string' && s.isWellFormed() && !s.includes('\0') && bytes(s)<=1024*1024;
const fail=error=>({error});
function version(id,text,n) {return digest(JSON.stringify([id,n,text])).slice(0,32);}

// One instance per authorized project/workspace. The host supplies the grant
// predicate (actor,id,verb) and already-authorized Edda snapshot constructor.
export function environment(create,initial,allowed) {
  const objects=new Map();
  function put(id,text) {
    const n=(objects.get(id)?.n??0)+1;
    objects.set(id,{n,text,version:version(id,text,n)});
  }
  for(const [id,text] of Object.entries(initial)) {
    if(!idOK(id)||!textOK(text)) throw Error('Invalid project object');
    put(id,text);
  }
  function attach(actor) {
    const seen=new Map();
    const can=(id,verb)=>idOK(id)&&allowed(actor,id,verb)===true;
    function read({id,start=1,count=100,context=true,revision}) {
      if(!can(id,'read')||!objects.has(id))return fail('unavailable');
      const x=objects.get(id);
      if(revision!==undefined&&revision!==x.version)return fail('changed: restart read');
      if(!Number.isSafeInteger(start)||start<1||!Number.isInteger(count)||count<1||count>100)return fail('invalid range');
      const lines=x.text.match(/[^\n]*\n|[^\n]+$/g)??[''];
      if(start>lines.length)return fail('invalid range');
      let text='',i=start-1;
      while(i<lines.length&&i<start-1+count&&bytes(text)+bytes(lines[i])<=8192)text+=lines[i++];
      if(i===start-1)return fail('line too long: use a bounded external view');
      const result={id,revision:x.version,start,text};
      if(i<lines.length)result.next=i+1;
      if(context) {
        // Filter before indexing. Paths only: no automatic injection of note contents.
        const records=[];
        for(const [key,val] of objects) if(can(key,'read')) {
          if(key.startsWith('knowledge/')&&key.endsWith('.md'))records.push({id:key,markdown:val.text});
          else if(key===id)records.push({id:key,paragraphs:['source']});
        }
        const related=create(records).impact(id).filter(r=>r.distance===1).slice(0,2).map(r=>r.id);
        if(related.length)result.related=related;
      }
      seen.set(id,{version:x.version,whole:start===1&&!result.next,from:lines.slice(0,start-1).join('').length,length:text.length});
      return result;
    }
    function write(req) {
      const {id,revision,create:initial,replace,edits}=req;
      if(!can(id,'read'))return fail('unavailable');
      if([initial,replace,edits].filter(v=>v!==undefined).length!==1)return fail('choose one operation');
      if(initial!==undefined) {
        if(!can(id,'create'))return fail('unavailable');
        if(objects.has(id)||revision!==undefined)return fail('create conflict');
        if(!textOK(initial))return fail('invalid text');
        put(id,initial);
      } else {
        if(!can(id,'write')||!objects.has(id))return fail('unavailable');
        const x=objects.get(id);
        if(!revision||revision!==x.version||seen.get(id)?.version!==revision)return fail('conflict: reread');
        let next=replace;
        if(edits!==undefined) {
          if(!Array.isArray(edits)||!edits.length||edits.length>16)return fail('invalid edits');
          const spans=[];
          for(const edit of edits) {
            if(!edit||!textOK(edit.old)||!edit.old||!textOK(edit.new))return fail('invalid edit');
            const at=x.text.indexOf(edit.old);
            if(at<0)return fail('not found');
            if(x.text.indexOf(edit.old,at+1)>=0)return fail('ambiguous: include more context');
            const window=seen.get(id);
            if(at<window.from||at+edit.old.length>window.from+window.length)return fail('read target range first');
            spans.push({at,end:at+edit.old.length,text:edit.new});
          }
          next=x.text;
          let limit=next.length;
          for(const s of spans.sort((a,b)=>b.at-a.at)) {
            if(s.end>limit)return fail('overlapping edits');
            next=next.slice(0,s.at)+s.text+next.slice(s.end);limit=s.at;
          }
        } else if(!seen.get(id).whole)return fail('replace requires one complete read');
        if(!textOK(next))return fail('invalid text');
        if(next===x.text)return {id,revision,changed:false};
        put(id,next);
      }
      seen.delete(id);
      return {id,revision:objects.get(id).version,changed:true};
    }
    return {read,write};
  }
  // Host only: simulate an observed external save, not a filesystem CAS.
  function external(id,text) {
    if(!objects.has(id)||!textOK(text))throw Error('Invalid external change');
    put(id,text);
  }
  return {attach,external};
}
