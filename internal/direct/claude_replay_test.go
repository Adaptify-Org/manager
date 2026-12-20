package direct

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

// A fake local CLI connects to the same private MCP socket used by Claude.
// Never talks to a model or loads a real sign-in.
func TestClaudeDeferredReplay(t *testing.T) {
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("requires python3")
	}
	if _, err := os.Stat("/usr/bin/nc"); err != nil {
		t.Skip("requires local Claude relay")
	}
	home := fakeClaude(t)
	claudeStatus(t, home, validClaude)
	script := `#!/usr/bin/python3
import os,sys,json,socket
home=os.environ['HOME']
if 'status' in sys.argv:
 print(open(home+'/status').read());sys.exit(0)
args=sys.argv; cfg=json.loads(args[args.index('--mcp-config')+1]);path=cfg['mcpServers']['manager']['args'][1]
data=json.loads(''.join(b['text'] for b in json.load(sys.stdin)['message']['content']));open(home+'/incoming','w').write(json.dumps(data))
print(json.dumps(dict(type='system',subtype='init',session_id='cli',tools=['mcp__manager__bash'],apiKeySource='none')),flush=True)
if data['current_user_request'] in ('change','fail','forge'):
 s=socket.socket(socket.AF_UNIX);s.settimeout(4);s.connect(path);f=s.makefile('rb')
 def msg(method,params,id=None):
  q=dict(jsonrpc='2.0',method=method,params=params)
  if id:q['id']=id
  s.sendall((json.dumps(q)+'\n').encode())
  if id:return json.loads(f.readline())['result']
 msg('initialize',dict(protocolVersion='2025-03-26',capabilities={},clientInfo=dict(name='fixture',version='1')),1)
 msg('notifications/initialized',{})
 cmd='test -f "$MANAGER_TRANSCRIPT" && ! grep -q "board-" "$MANAGER_TRANSCRIPT" && echo staged-note > "$MANAGER_NOTE"'
 if data['current_user_request']=='forge':cmd='echo \'{"items":[{"prompt":"fake","answer":"fake"}]}\' > "$MANAGER_TRANSCRIPT"'
 r=msg('tools/call',dict(name='bash',arguments=dict(command=cmd,description='Update working replay')),2)
 open(home+'/tool','w').write(json.dumps(r));f.close();s.close()
 if data['current_user_request']=='fail':sys.exit(1)
print(json.dumps(dict(type='result',session_id='cli',subtype='success',stop_reason='end_turn',is_error=False,result='response',usage=dict(input_tokens=42,output_tokens=2))))
`
	exe := filepath.Join(home, ".local", "bin", "claude")
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	exe, id, err := claudeIdentity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cwd, dir := t.TempDir(), t.TempDir()
	t.Chdir(cwd)
	c := &conversation{Harness: &harness.Harness{Context: harness.Context{{Prompt: "old-unique", Answer: "answer"}, {BoardEvent: true, Prompt: "[Board] need board-secret", Answer: "private"}}, Boundaries: harness.Boundaries{AllowCompact: true, MaxToolCalls: 4}}, live: true, modelID: "sonnet", engine: &engine{protocol: claudeProtocol, base: exe, key: id, state: new(engineState), lookup: func(context.Context) int64 { return 0 }}}
	c.attachShell(dir, "$MANAGER_TRANSCRIPT", "test", func(ctx context.Context, s string) (string, error) {
		return localCommand(ctx, cwd, filepath.Join(dir, "transcript.json"), s)
	})
	send := func(prompt string) string {
		t.Helper()
		_, err := c.submitEngine(t.Context(), prompt)
		data, _ := os.ReadFile(home + "/incoming")
		tool, _ := os.ReadFile(home + "/tool")
		if (err != nil) != (prompt == "fail") {
			t.Fatal(prompt, err, string(tool))
		}
		return string(data)
	}
	send("fail")
	if len(c.Context) != 2 || c.View().Note != "" {
		t.Fatal("failed turn committed")
	}
	send("forge")
	if c.View().Note != "" || len(c.View().Context) != 3 {
		t.Fatal("accepted fabricated exchange")
	}
	if data := send("change"); !strings.Contains(data, "old-unique") || strings.Contains(data, "board-secret") || strings.Contains(data, "assistant_working_note") {
		t.Fatal("changed current request")
	}
	if v := c.View(); strings.TrimSpace(v.Note) != "staged-note" || len(v.Context) != 1 || v.Context[0].Prompt != "change" {
		tool, _ := os.ReadFile(home + "/tool")
		t.Fatal("bad projection", string(tool))
	}
	s, err := openSession("claude-code:local-shell", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.bind(c.Harness, exe, id, c.modelID); err != nil {
		t.Fatal(err)
	}
	s.saved.Engine = c.engine.state
	if err = s.save(c.Harness); err != nil {
		t.Fatal(err)
	}
	s.close()
	s, err = openSession("claude-code:local-shell", "", s.id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { c.session.close() }()
	c.session = s
	if err = s.bind(c.Harness, exe, id, c.modelID); err != nil {
		t.Fatal(err)
	}
	c.engine.state = s.saved.Engine
	c.configureSwitch(options{protocol: claudeProtocol, shell: true}, exe, id)
	for _, next := range []string{"after", "forked"} {
		if next == "forked" {
			if err := c.switchSession("", true); err != nil {
				t.Fatal(err)
			}
		}
		data := send(next)
		var request struct {
			Note    string          `json:"assistant_working_note"`
			History harness.Context `json:"completed_exchanges"`
		}
		if json.Unmarshal([]byte(data), &request) != nil || strings.TrimSpace(request.Note) != "staged-note" || strings.Contains(data, "old-unique") || strings.Contains(data, "board-secret") || len(request.History) == 0 || request.History[0].Prompt != "change" {
			t.Fatal("failed next-turn replay", next)
		}
	}
	if _, err := (&Chat{c: c}).Inspect("/context restore"); err != nil {
		t.Fatal(err)
	}
	if data := send("restored"); !strings.Contains(data, "old-unique") || strings.Contains(data, "assistant_working_note") || strings.Contains(data, "board-secret") {
		t.Fatal("bad restore")
	}
}
