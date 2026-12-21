const string={type:'string'};
const object=(properties,required)=>({type:'object',properties,required,additionalProperties:false});
function tool(name,description,properties,required){
  return {name,description,inputSchema:object(properties,required),annotations:{readOnlyHint:name==='read',openWorldHint:false}};
}
export function tools(arm){
  if(!['A','B','C'].includes(arm))throw Error('Unknown arm');
  const shell=tool('bash','Run Bash in the project (Debian slim: grep, sed, awk, coreutils; no Python, Node or network). Working directory resets each call. Output capped at 8192 bytes.',{command:string},['command']);
  if(arm==='A')return [shell];
  const c=arm==='C';
  const view=tool('read','Read project text from line start (1-based), up to count lines (default 100, max 100) and 8192 bytes.'+(c?' Returns revision and optionally related project paths. Pass revision for consistent paging.':''),{
    id:string,start:{type:'integer'},count:{type:'integer'},...(c?{revision:string,context:{type:'boolean',default:true}}:{})},['id']);
  const save=tool('write','Write a project file. Choose one: create if absent, replace entire file, or edits (unique exact old/new pairs applied together).'+(c?' For updates pass revision from read. Edit only the latest read range; replace requires one complete read.':''),{
    id:string,...(c?{revision:string}:{}),create:string,replace:string,edits:{type:'array',items:object({old:string,new:string},['old','new'])}},['id']);
  return [shell,view,save];
}
