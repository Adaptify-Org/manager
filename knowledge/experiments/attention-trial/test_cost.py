import json
from pathlib import Path
import tempfile
import unittest
from cost import GUIDE, PLAN, grade, changed, totals
from prepare import git

class Grade(unittest.TestCase):
    def patch(self,name,old,new):
        with tempfile.TemporaryDirectory() as tmp:
            repo=Path(tmp)
            git(repo,'init','--template=','-q','-b','main')
            (repo/name).write_text(old)
            git(repo,'add','.')
            (repo/name).write_text(new)
            return git(repo,'diff')
    def test_scoring(self):
        for _,_,initial,answer in PLAN.values():
            before=json.dumps(initial,indent=2)+'\n'
            patch=self.patch('expect.json',before,json.dumps(answer,indent=2)+'\n')
            self.assertTrue(grade(patch,before,answer))
            self.assertFalse(grade(patch,before,initial))
            self.assertFalse(grade(patch+patch,before,answer))
            self.assertFalse(grade(b'',before,answer))
        self.assertFalse(grade(self.patch('expect.json','{}\n','{"x":true}\n'),'{}\n',{'x':1}))
        self.assertFalse(grade(self.patch('expect.json','{}\n','{"x":2,"x":1}\n'),'{}\n',{'x':1}))
    def test_guide(self):
        after=GUIDE+'new content\n'
        self.assertEqual(changed(self.patch('guide.md',GUIDE,after),'guide.md',GUIDE),after)
        self.assertIsNone(changed(self.patch('other.md',GUIDE,after),'guide.md',GUIDE))
    def test_unknown_usage(self):
        row=dict(calls=[dict(input=10,output=5),dict(completed=False)],tools=1,seconds=2,duplicate_commands=0)
        self.assertIsNone(totals([row])['input'])
        self.assertEqual(totals([row])['requests'],2)

if __name__=='__main__': unittest.main()
