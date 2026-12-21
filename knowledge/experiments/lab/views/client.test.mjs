import {test} from 'node:test';
import assert from 'node:assert/strict';
import {environment} from '../objects/store.mjs';
import {compact} from './client.mjs';
const id='file',other='other',text='first\nsecond\n';
const edit={id,edits:[{old:'first',new:'one'}]};
function setup(allowed=()=>true) {
  const owner=environment(()=>({impact:()=>[]}),{[id]:text,[other]:text},allowed);
  return {owner,a:compact(owner.attach('a')),b:compact(owner.attach('b'))};
}
test('implicit first write, no guess after a second revision',()=>{
  const {a,b}=setup();
  assert.ok(a.write(edit).error);
  assert.deepEqual(a.read({id}),{id,start:1,text});
  assert.ok(b.write(edit).error);
  assert.equal(a.write(edit).changed,true);
  assert.ok(a.write(edit).error);
  const next=a.read({id});
  assert.ok(next.view);
  assert.ok(a.write({id,replace:'stale'}).error);
  assert.equal(a.write({id,replace:text,view:next.view}).changed,true);
});
test('delayed implicit requests cannot acquire a newer snapshot through an intervening read',()=>{
  const {a,owner}=setup();a.read({id});owner.external(id,'first\nnew\n');
  const newer=a.read({id});
  assert.ok(newer.view);assert.ok(a.write(edit).error);
  assert.ok(a.write({id,view:'v1',replace:text}).error);
  assert.equal(a.write({...edit,view:newer.view}).changed,true);
});
test('compact conflict never auto-commits, explicit retry keeps the other edit',()=>{
  const {a,b}=setup();a.read({id});b.read({id});
  b.write({id,edits:[{old:'second',new:'two'}]});
  const r=a.write(edit);
  assert.deepEqual(r.difference,{line:2,before:'second',after:'two'});
  assert.ok(r.view);assert.ok(a.write(edit).error);
  assert.ok(a.write({id,replace:text,view:r.view}).error);
  assert.equal(b.read({id}).text,'first\ntwo\n');
  assert.equal(a.write({...edit,view:r.view}).changed,true);
  assert.equal(b.read({id}).text,'one\ntwo\n');
});
test('a second race invalidates a recovery handle',()=>{
  const {a,owner}=setup();a.read({id});owner.external(id,'first\ntwo\n');
  const r=a.write(edit);owner.external(id,'first\nagain\n');
  const next=a.write({...edit,view:r.view});assert.ok(next.error);assert.notEqual(next.view,r.view);
  assert.ok(a.write({...edit,view:r.view}).error);
  assert.equal(a.write({...edit,view:next.view}).changed,true);
});
test('no misleading preview for multiple changes, long lines or same-content saves',()=>{
  for(const newText of ['one\ntwo\n','first\n'+'a'.repeat(600)+'\n',text,'first\nother\nnew\n']){
    const {a,owner}=setup();a.read({id});owner.external(id,newText);
    const r=a.write(edit);assert.ok(r.error);assert.equal(r.difference,undefined);assert.equal(r.view,undefined);
    assert.ok(a.write(edit).error);assert.ok(a.read({id}).view);
  }
});
test('paging remains consistent, and a partial read cannot truncate or edit outside its window',()=>{
  const {a,owner}=setup();const first=a.read({id,count:1});
  assert.ok(first.view);assert.ok(a.write({id,replace:'bad'}).error);
  assert.equal(a.read({id,start:2,view:first.view}).text,'second\n');assert.ok(a.write(edit).error);
  owner.external(id,'new\nsecond\n');
  assert.ok(a.read({id,start:2,view:first.view}).error);
  const r=a.write({id,edits:[{old:'second',new:'xx'}]});assert.ok(r.error);assert.equal(r.difference,undefined);
});
test('revoked rights cannot expose change details; create still checks conflicts',()=>{
  let granted=true;const {a,owner}=setup(()=>granted);
  assert.ok(a.write({id:'new',create:'new'}).changed);assert.ok(a.write({id:'new',create:'x'}).error);
  a.read({id});owner.external(id,'first\nprivate\n');granted=false;
  assert.deepEqual(a.write(edit),{error:'unavailable'});
});
test('conflicting change to target is never guessed or applied',()=>{
  const {a,owner}=setup();a.read({id});owner.external(id,'changed\nsecond\n');
  const result=a.write(edit);assert.ok(result.view);
  assert.equal(a.write({...edit,view:result.view}).error,'not found');
  assert.equal(a.read({id}).text,'changed\nsecond\n');
});
