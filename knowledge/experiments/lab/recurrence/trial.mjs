import {project,trials} from '../scripts/trial.mjs';
export {image,tool} from '../scripts/trial.mjs';
export const order={matrix:'CF',routes:'FC',reports:'CF'};
export const task=(topic,n)=>(n===1?'':'New input batch '+n+' is ready. ')+trials[topic].task;
// Keep the previous output and any contributed files; replace only incoming data.
export function batch(topic,n,previous={}) {
  const files=project(topic,n>1);
  if(n>=3){
    const put=(key,o)=>files[key]=JSON.stringify(o,null,2)+'\n';
    if(topic==='matrix'){
      files['modes.txt']=n===3?'normal\noffline\nrecovery\ncanary\n':'normal\noffline\ncanary\n';
      const blocked=n===3?{east:['normal','canary'],west:['offline'],ridge:['recovery']}:{south:['canary'],lake:['offline']};
      for(const path in files)if(path.endsWith('/config.json'))put(path,{blocked:blocked[path.split('/')[1]]??[]});
    }else if(topic==='routes'){
      for(const path in files)if(path.startsWith('sites/')){
        const site=JSON.parse(files[path]);
        put(path,{...site,enabled:site.name!==(n===3?'oak':'ash'),target:'wave-'+n+'-'+site.target});
      }
      put('sites/alder.json',{name:'alder',enabled:n===3,target:'edge-'+n,note:'local'});
    }else{
      for(const path in files)if(path.startsWith('logs/'))files[path]+=JSON.stringify({id:'extra',code:200,ms:100+n})+'\n';
      files['logs/lime.jsonl']=JSON.stringify({id:'lime',code:200,ms:n===3?100:99})+'\n';
    }
  }
  const out={...previous,...files};
  for(const key of Object.keys(previous))if(!/^(?:adapters|sites|logs)\//.test(key)&&key!=='modes.txt')out[key]=previous[key];
  return out;
}
