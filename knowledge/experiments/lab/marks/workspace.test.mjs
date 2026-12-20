import {test} from 'node:test';
import assert from 'node:assert/strict';
import {workspace,hash} from './workspace.mjs';
const files={a:'old',b:'other'},path='a',text='Could be stale.';
const edit={path,old_text:'old',new_text:'updated'};
test('standalone observation requires a visible, previously read file, not just a path',()=>{
  const {act}=workspace({files,mode:'separate'});
  assert.throws(()=>act('observe',{path,text}));
  assert.throws(()=>act('read',{path:'../private'}));
  assert.throws(()=>act('read',{path:'__proto__'}));
  assert.equal(act('read',{path}),'old');
  assert.deepEqual(JSON.parse(act('observe',{path,text})).recorded,{path,text,revision:hash('old')});
  assert.throws(()=>act('observe',{path,text}));
  act('edit',edit);
  assert.deepEqual(JSON.parse(act('read',{path})),{file:'updated',observation:{stale:true}});
});
test('inline observation is atomic with edit; plain edits need no mark',()=>{
  const {act}=workspace({files,mode:'inline'});
  assert.throws(()=>act('edit',{...edit,observation:'x'.repeat(321)}));
  assert.throws(()=>act('edit',{...edit,old_text:'absent',observation:text}));
  assert.equal(act('read',{path}),'old');
  assert.deepEqual(JSON.parse(act('edit',{...edit,observation:text})).recorded,{path,text,revision:hash('updated')});
  assert.equal(act('edit',{path:'b',old_text:'other',new_text:'new'}),'new');
});
test('only a matching read exposes an observation, never as an instruction or a new file',()=>{
  const marks=[{path,text,revision:hash('old')}];
  assert.throws(()=>workspace({files:{b:'other'},mode:'reader',marks}));
  const {act}=workspace({files,mode:'reader',marks});
  assert.equal(act('list',{}),'a\nb');
  assert.equal(act('read',{path:'b'}),'other');
  assert.equal(JSON.parse(act('read',{path})).observation.untrusted_data,text);
  assert.throws(()=>act('observe',{path,text}));
  assert.throws(()=>act('edit',{...edit,observation:text}));
  assert.equal(act('edit',edit),'updated');
  assert.equal(JSON.parse(act('read',{path})).observation.stale,true);
});
