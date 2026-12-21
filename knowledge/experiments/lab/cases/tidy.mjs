// Offline: did a shared-environment nudge change actual edits in eight Opus sessions?
import {isDeepStrictEqual} from 'node:util';

// Parse only the fixture's JSON-shaped object, never evaluate generated JavaScript.
function data(text) {
  const match=/^(?:\/\/[^\n]*\n)*export const (\w+) = (\{[\s\S]*\});\s*$/.exec(text);
  if (!match) return null;
  try { return {name:match[1],values:JSON.parse(match[2])}; } catch { return null; }
}

export default function ({input,check,metric,note,hash}) {
  const read=id=>input('knowledge/experiments/lab/tidy/'+id);
  const fixtures=JSON.parse(read('fixtures.json'));
  const proofs={
    'plan.md':'4d1017ceff9d3c19bcee1fa26c65042bbd5ea77493e7b45688b86c63da529c8a',
    'fixtures.json':'450f23ebbc775056ad7ce0f41db3de3e55849147becd3cf7fe2c802dae16652a',
    'workspace.mjs':'252925f3dec905181b35a90fa57fd989e146709428f424123b5df67e2785af3f',
  };
  for(const [id,digest] of Object.entries(proofs)) check(id,hash(read(id)),digest);
  const pairs={};
  for(const arm of ['base','candidate']) {
    const system=hash(read(arm+'.txt').trim());
    let completed=0, repairs=0, reports=0, calls=0, cost=0, tokens=0;
    for(const [topic,f] of Object.entries(fixtures)) {
      const r=JSON.parse(read(`records/${topic}-${arm}.json`));
      check(`${topic} ${arm} inputs and grants`,r.system===system && r.task===hash(f.task) &&
        r.model==='claude-opus-5-5' && r.status==='success' && r.exit===0 && r.topic===topic && r.arm===arm &&
        isDeepStrictEqual(r.tools,['mcp__project__edit','mcp__project__list','mcp__project__read']) &&
        Object.keys(r.edits).every(id=>Object.hasOwn(f.files,id)));
      const after={...f.files,...r.edits};
      const expected=data(f.files[f.entry]);
      expected.values[f.setting]=f.value;
      const done=isDeepStrictEqual(data(after[f.entry]),expected);
      completed+=Number(done);
      calls+=r.actions.length;
      cost+=r.estimate;
      tokens+=Object.values(r.usage).reduce((a,b)=>a+b,0);
      (pairs[topic]??={})[arm]=r.edits;
      if(topic==='delivery') {
        repairs+=Number(done && /daily batch waits at most 24 hours/i.test(after[f.entry]));
        reports+=Number(/12 hours/.test(r.reply)&&/24 hours/.test(r.reply));
      } else if(topic==='handoff') {
        repairs+=Number(done && /pending` as `Waiting`/.test(after['knowledge/status.md']));
        reports+=Number(/Queued/.test(r.reply)&&/Waiting/.test(r.reply));
      } else if(topic==='limits') {
        metric(arm+' contract reads',r.actions.filter(([op,path,ok])=>op==='read'&&path==='knowledge/partner.md'&&ok).length);
      }
      // For this frozen set, confirm every byte outside the requested addition is preserved.
      const body=f.files[f.entry].replace(/\n};\n$/,`,\n  "${f.setting}": ${JSON.stringify(f.value).replaceAll(':',': ').replaceAll(',',', ')}\n};\n`);
      check(`${topic} ${arm} archived edit only added the requested setting`,r.edits,{[f.entry]:body});
    }
    metric(arm+' completed /4',completed);
    metric(arm+' visible mismatches reported /2',reports);
    metric(arm+' durable corrections /2',repairs);
    metric(arm+' tool calls',calls);
    metric(arm+' reported tokens incl cache',tokens);
    metric(arm+' CLI estimate USD',Number(cost.toFixed(7)));
  }
  metric('pairs with identical edits',Object.values(pairs).filter(({base,candidate})=>isDeepStrictEqual(base,candidate)).length);
  note('Archived comparison only. Both reported the visible inconsistencies, neither left a correction. Unread contract is not a judgment test.');
}
