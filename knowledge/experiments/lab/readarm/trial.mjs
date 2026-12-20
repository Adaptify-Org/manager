import {cases as previous,tools as prior} from '../views/trial.mjs';
export const cases=Object.fromEntries(Object.entries(previous).map(([id,f],i)=>[id,{...f,order:i%2?'RA':'AR'}]));
export function tools(arm){
  if(!['A','R'].includes(arm))throw Error('Unknown arm');
  return prior('C').slice(0,arm==='A'?1:2);
}
