"""Offline prefix and compaction check. Pass the absolute path to the Manager binary."""
import json, tempfile, pathlib, os, http.server, threading, subprocess, sys,time
class Handler(http.server.BaseHTTPRequestHandler):
 def log_message(self,*a):pass
 def do_GET(self):
  self.send_response(200);self.end_headers();self.wfile.write(b'{"data":[{"id":"fixture","context_window":42000}]}')
 def do_POST(self):
  raw=self.rfile.read(int(self.headers['content-length']));q=json.loads(raw);obs['calls']+=1
  if b'Only output a structured summary' in raw:
   obs['summary']+=1; answer='fixture-summary'
  else:
   assert q['messages'][-1]['role']=='user'
   if obs['mode']=='100':
    previous=obs['prefix'];assert q['messages'][:len(previous)]==previous
    obs['prefix']=q['messages'];assert q['messages'][-1]['content']==f'prompt{obs["turn"]:03d}'
   answer='reply%03d'%obs['turn'];obs['turn']+=1
  result={'choices':[{'message':{'role':'assistant','content':answer},'finish_reason':'stop'}], 'usage':{'prompt_tokens':39000 if obs['mode']=='compact' else obs['turn']*100,'completion_tokens':11,'prompt_tokens_details':{'cached_tokens':50}}}
  self.send_response(200);self.send_header('Content-type','application/json');self.end_headers();self.wfile.write(json.dumps(result).encode())
server=http.server.ThreadingHTTPServer(('127.0.0.1',0),Handler);threading.Thread(target=server.serve_forever,daemon=True).start()
for mode,groups,turns in [('100',10,10),('compact',4,2)]:
 obs=dict(mode=mode,turn=0,calls=0,summary=0,prefix=[]);start=time.monotonic()
 with tempfile.TemporaryDirectory() as td:
  cwd=pathlib.Path(td);env=dict(PATH="/usr/bin:/bin",HOME=td,MANAGER_HOME=str(cwd/'state'),MANAGER_BASE_URL=f'http://127.0.0.1:{server.server_port}/v1',MANAGER_MODEL='fixture',MANAGER_API_KEY='fixture-key')
  def call(args,text):
   r=subprocess.run([sys.argv[1],'harness']+args,cwd=td,env=env,input=text,capture_output=True,text=True,timeout=60);assert r.returncode==0,r.stderr[-250:];return r.stdout
  for i in range(groups):
   prompts=['prompt%03d'%j+(' '+('older '*24000) if mode=='compact' else '') for j in range(i*turns,(i+1)*turns)]
   call((['-c'] if i else [])+(['--auto-compact'] if mode=='compact' else []),'\n'.join(prompts)+'\n')
  if mode=='compact':assert obs['summary']>=2;call(['-c'],'/context restore\n')
  state=json.loads(next((cwd/'state').rglob('session.json')).read_text());history=state['Transcript']['History'];text=state['Engine']['Items'];assert len(history)==groups*turns
  for j in range(groups*turns):assert f'prompt{j:03d}' in text and f'reply{j:03d}' in text
  print(mode,'passed. launches',groups,'turns',obs['turn'],'calls',obs['calls'],'summaries',obs['summary'],'seconds',round(time.monotonic()-start,1))
server.shutdown()
