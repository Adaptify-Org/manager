// A view belongs to one Actor session on one serialized project owner.
// Tokens disambiguate observations, not access rights. The underlying owner
// checks permissions, exact spans, and the internal revision on every update.
export function compact(client) {
  const views=new Map();
  let sequence=0;
  const invalid=error=>({error});
  const required=v=>v.explicit?{view:v.key}:{};
  function remember(id,page,count) {
    const prior=views.get(id);
    const changed=prior&&prior.page.revision!==page.revision;
    const v={page,count,explicit:!!(prior?.explicit||changed),
      key:prior&&!changed?prior.key:'v'+(++sequence)};
    views.set(id,v);
    return v;
  }
  function read({id,view,start=1,count=100,context=true}) {
    const old=views.get(id);
    if(view!==undefined&&view!==old?.key)return invalid('unknown view: read again');
    const page=client.read({id,start,count,context,revision:view===undefined?undefined:old.page.revision});
    if(page.error)return page;
    const v=remember(id,page,count);
    const {revision,...rest}=page;
    return {...rest,...(v.explicit||page.next||start!==1?{view:v.key}:{})};
  }
  function conflict(id,old) {
    // Do not suggest a partial delta is the entire intervening change.
    // Only show a complete one-line difference on two small, whole views.
    const first=old.page;
    if(first.start!==1||first.next)return invalid('changed: not applied; reread');
    const page=client.read({id,count:old.count,context:false});
    if(page.error)return page;
    const now=remember(id,page,old.count);
    now.needRead=true;
    const a=first.text.split('\n'),b=page.text.split('\n');
    if(page.next||a.length!==b.length)return invalid('changed: not applied; reread');
    const lines=a.map((s,i)=>s!==b[i]?i:-1).filter(i=>i>=0);
    const i=lines[0];
    if(lines.length!==1||Buffer.byteLength(a[i]+b[i])>512)return invalid('changed: not applied; reread');
    now.needRead=false;
    now.delta=true;
    return {error:'changed: not applied; use view for exact edits or reread',...required(now),
      difference:{line:i+1,before:a[i],after:b[i]}};
  }
  function write({id,view,create,edits,replace}) {
    const old=views.get(id);
    if(create!==undefined&&view!==undefined)return invalid('create takes no view');
    if(create===undefined){
      if(!old||old.needRead)return invalid('read first');
      if((view!==undefined||old.explicit)&&view!==old.key)return invalid('use the view from your read');
      if(old.delta&&replace!==undefined)return invalid('reread before replacing');
    }
    const result=client.write({id,create,edits,replace,revision:create===undefined?old.page.revision:undefined});
    if(result.error==='conflict: reread'&&old)return conflict(id,old);
    if(result.error)return result;
    if(result.changed&&old)old.needRead=true;
    return {id,changed:result.changed};
  }
  return {read,write};
}
