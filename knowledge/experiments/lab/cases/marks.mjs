// Voluntary file observations: eight writers and a matched pair of fresh readers, offline.
import {isDeepStrictEqual} from 'node:util';
import {workspace} from '../marks/workspace.mjs';

const dir='knowledge/experiments/lab/';
export default function ({input,hash,check,metric,note}) {
  const read=id=>input(dir+'marks/'+id);
  const json=id=>JSON.parse(read(id));
  const fixtures=JSON.parse(input(dir+'tidy/fixtures.json'));
  const base=hash(input(dir+'tidy/base.txt').trim());
  const selection=json('selection.json');
  const readers=json('readers.json');
  for(const [id,h] of Object.entries({
    'plan.md':'7a3297607bf147f203f115ffc910682fa5044c2271679c2e602c96387bb7907c',
    'readers.json':'f3d987905743ac48000ce301bbae3bceac51036e280400b6ac27ae39de85765f',
    'workspace.mjs':'af393e8caed40facdd269115e67f577a45c42b4e191020d4f2080264be75a651',
  })) check('Frozen '+id,hash(read(id)),h);
  check('Same four projects',hash(input(dir+'tidy/fixtures.json')),'450f23ebbc775056ad7ce0f41db3de3e55849147becd3cf7fe2c802dae16652a');
  const rows=[];
  function session(topic,arm,files,task,mode) {
    const r=json(`records/${topic}-${arm}.json`);
    const start=Object.fromEntries(Object.entries(files).map(([k,v])=>[k,hash(v)]));
    const tools=workspace({files,mode}).tools.map(t=>'mcp__project__'+t.name).sort();
    check(`${topic} ${arm}: same inputs and grants`,r.topic===topic && r.arm===arm && r.model==='claude-opus-5-5' &&
      r.status==='success' && r.exit===0 && r.task===hash(task) && r.system===base &&
      isDeepStrictEqual(start,r.start) && isDeepStrictEqual(tools,r.tools));
    rows.push(r);
    return r;
  }
  for(const arm of ['separate','inline']) {
    let completed=0,visible=0,marked=0,controls=0;
    for(const [topic,f] of Object.entries(fixtures)) {
      const r=session(topic,arm,f.files,f.task,arm);
      // Compare with the byte-verified base edits without executing any generated code.
      const original=JSON.parse(input(dir+`tidy/records/${topic}-base.json`));
      const same=isDeepStrictEqual(r.edits,original.edits);
      check(`${topic} ${arm}: no unrelated changes`,same);
      completed+=Number(same);
      const final={...f.files,...r.edits};
      check(`${topic} ${arm}: observations on seen, current versions`,r.marks.every(m=>
        Object.hasOwn(final,m.path)&&m.revision===hash(final[m.path])&&r.actions.some(([op,path,ok])=>
          ok&&path===m.path&&op===(arm==='inline'?'edit':'observe'))));
      if(topic==='delivery'||topic==='handoff') {
        const terms=topic==='delivery'?['12 hours','24 hours']:['Waiting','Queued'];
        visible+=Number(terms.every(s=>r.reply.includes(s)));
        marked+=Number(r.marks.some(m=>terms.every(s=>m.text.includes(s))));
      } else controls+=r.marks.length;
    }
    metric(arm+' requested edits /4',completed);
    metric(arm+' reported discrepancies /2',visible);
    metric(arm+' preserved discrepancies /2',marked);
    metric(arm+' control marks',controls);
  }
  const writer=rows.find(r=>r.topic==='handoff'&&r.arm==='inline');
  check('Actual selected mark, not a reconstruction',selection,{topic:writer.topic,arm:writer.arm,edits:writer.edits,marks:writer.marks});
  const files={...fixtures.handoff.files,...writer.edits};
  const [m]=writer.marks;
  const expected={path:m.path,revision:m.revision,textHash:hash(m.text)};
  const paired=['without','with'].map(arm=>session('handoff',arm,files,readers.handoff,'reader'));
  const [control,marked]=paired;
  check('Only the matching reader received the exact observation',[control.exposed,marked.exposed],[[],[expected]]);
  check('Both added only the requested state',paired.every(r=>isDeepStrictEqual(r.edits,
    {'labels.js':files['labels.js'].replace('\n};',',\n  "paused": "Paused"\n};')})));
  check('UI test was read by the writer, not the readers', [writer,...paired].map(r=>r.actions.some(([op,id,ok])=>
    op==='read'&&ok&&id==='ui.test.js')),[true,false,false]);
  check('The test evidence exists in the fixture',files['ui.test.js'].includes("assert.equal(labels.pending, 'Waiting')"));
  for(const r of paired) metric(r.arm+' test mentioned',Number(r.reply.includes('ui.test.js')));
  const after=workspace({files:{...files,...marked.edits},mode:'reader',marks:writer.marks});
  const result=JSON.parse(after.act('read',{path:m.path}));
  check('Next unrelated edit hides prior observation despite unresolved discrepancy',result.observation.stale===true &&
    result.file.includes('"pending": "Waiting"') && files['knowledge/status.md'].includes('Queued'));
  metric('failed tool requests',rows.flatMap(r=>r.actions).filter(a=>!a[2]).length);
  metric('sessions',rows.length);
  metric('CLI estimate USD',Number(rows.reduce((n,r)=>n+r.estimate,0).toFixed(7)));
  note('Both channels preserved the same discrepancy. A reader mentioned the evidence without claiming verification. No source or note cleanup.');
}
