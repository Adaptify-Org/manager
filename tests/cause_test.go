package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"manager/internal/driver"
	"manager/internal/testenv"
)

// failure is a code with the cause a failed run should carry.
type failure struct {
	code  string
	cause driver.Cause
}

// An answer that misses the request's schema, and a reply Manager cannot
// read, keep their codes and gain a cause on both engines. The cause shows
// in the result, the Process history, its events and stats, and holds no
// text from the answer: secret-marker stands for model text.
// Verifies: F1.7.
func TestFailureCause(t *testing.T) {
	const schema = `{"type":"object","additionalProperties":false,"required":["verdict"],"properties":{"verdict":{"enum":["pass","fail"]},"notes":{"type":"array","items":{"type":"object","properties":{"line":{"type":"integer"}}}}}}`
	answers := map[string]string{
		"missing": `{"notes":[]}`,
		"type":    `{"verdict":"pass","notes":[{"line":"secret-marker"}]}`,
		"extra":   `{"verdict":"pass","secret-marker":1}`,
		"text":    "secret-marker",
		// Past the 2 MiB limit on a reply.
		"large": strings.Repeat("secret-marker ", 200000),
	}
	const session = "01234567-abcd-1234-dead-0123456789ab"
	start := `{"type":"stream_started","session_id":"` + session + `"}` + "\n"
	stop := `{"type":"stream_stopped","reason":"normal","finish_reason":"stop","session_id":"` + session + `"}` + "\n"
	choice := func(text string) string {
		data, _ := json.Marshal(map[string]string{"type": "agent_choice", "content": text})
		return string(data) + "\n"
	}
	// An engine that exits with an error: after an error event, before any
	// event, or part way through its stream.
	docker := map[string]string{"empty": "", "cut": start + choice("secret-marker"), "unknown": start + `{"type":"secret-marker"}` + "\n" + choice("x") + stop,
		"event": start + `{"type":"error","error":"engine-words in its error event"}` + "\n", "broke": "", "half": start + choice("x")}
	for name, text := range answers {
		docker[name] = start + choice(text) + stop
	}
	begin := `{"type":"system","subtype":"init","session_id":"SESSION","tools":["StructuredOutput"],"mcp_servers":[],"permissionMode":"dontAsk","model":"claude-sonnet-4-5"}` + "\n"
	said := func(text string) string {
		data, _ := json.Marshal(text)
		return `{"type":"assistant","session_id":"SESSION","message":{"id":"m1","content":[{"type":"text","text":` + string(data) + `}]}}` + "\n"
	}
	result := func(object string) string {
		if object != "" {
			object = `,"structured_output":` + object
		}
		return `{"type":"result","subtype":"success","session_id":"SESSION","result":"secret-marker"` + object + "}\n"
	}
	claude := map[string]string{
		"empty": "", "cut": begin + said("secret-marker"), "unknown": begin + `{"type":"secret-marker","session_id":"SESSION"}` + "\n" + result(`{"verdict":"pass"}`),
		"missing": begin + result(answers["missing"]), "type": begin + result(answers["type"]), "extra": begin + result(answers["extra"]),
		"text": begin + said("secret-marker") + result(""), "large": begin + said(answers["large"]),
		"event": begin + `{"type":"result","subtype":"error_during_execution","session_id":"SESSION","is_error":true,"result":"engine-words in its error event"}` + "\n",
		"broke": "", "half": begin + said("x"),
	}
	missing := failure{"invalid_result", driver.Cause{Reason: "missing", Path: "/verdict"}}
	common := map[string]failure{
		"missing": missing,
		"type":    {"invalid_result", driver.Cause{Reason: "type", Path: "/notes/*/line"}},
		"extra":   {"invalid_result", driver.Cause{Reason: "unexpected", Path: "/"}},
		"cut":     {"invalid_response", driver.Cause{Reason: "cut_off"}},
		"unknown": {"invalid_response", driver.Cause{Reason: "unknown_event"}},
		"event":   {"driver_failed", driver.Cause{Reason: "engine_error"}},
		"broke":   {"driver_failed", driver.Cause{Reason: "exit"}},
		"half":    {"driver_failed", driver.Cause{Reason: "no_result"}},
	}
	with := func(more map[string]failure) map[string]failure {
		for name, f := range common {
			more[name] = f
		}
		return more
	}
	pick := `for name in missing type extra text large empty cut unknown event broke half; do
  case "$input" in *"\"prompt\":\"$name\""*)
    echo "engine-words on stderr for $name" >&2
    sed "s/SESSION/$session/g" "$folder/$name"
    case $name in event|broke|half) exit 3;; esac
    exit;;
  esac
done
exit 9
`
	for _, engine := range []struct {
		driver, model, script string
		replies               map[string]string
		want                  map[string]failure
	}{
		{"docker-agent", "openai/gpt-5", agentDoctor + `input=$(cat); folder=$DOCKER_AGENT_DATA_DIR; session=none
` + pick, docker, with(map[string]failure{
			"text":  {"invalid_result", driver.Cause{Reason: "not_json"}},
			"large": {"driver_failed", driver.Cause{Reason: "too_large"}},
			"empty": {"invalid_response", driver.Cause{Reason: "empty"}},
		})},
		// The CLI hands over only its tool's object, so an answer in text
		// alone is absent; a line past the limit has its own code.
		{"claude", "anthropic/claude-sonnet-4-5", `if test "$*" = "auth status --json"; then echo '{"loggedIn": true}'; exit 0; fi
input=$(cat); folder=$CLAUDE_CONFIG_DIR
while test "$1" != --session-id; do shift; done
session=$2
` + pick, claude, with(map[string]failure{
			"text":  {"invalid_result", driver.Cause{Reason: "absent"}},
			"large": {"response_too_large", driver.Cause{Reason: "too_large"}},
			"empty": {"init_missing", driver.Cause{Reason: "empty"}},
		})},
	} {
		t.Run(engine.driver, func(t *testing.T) {
			if engine.driver == "claude" {
				testenv.NeedUserName(t)
			}
			s := newSandbox(t)
			path := s.register("chat", "docker-agent\nmodel: "+engine.model)
			dir := realDir(t)
			for name, reply := range engine.replies {
				write(t, filepath.Join(dir, name), reply)
			}
			write(t, path, fmt.Sprintf(`version: 3
accounts:
  main: {provider: %s, driver: %s, executable: %q, config_dir: %q}
connections:
  approved: {actor: chat, identity: app, role: chat, accounts: [main]}
`, providerOf(engine.model), engine.driver, script(t, dir, engine.driver, engine.script), dir))
			var outputs []string
			for name, want := range engine.want {
				r := s.task("chat", fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":%q,"schema":%s}}`, name, name, schema), false)
				data, _ := json.Marshal(r)
				if r.Error != want.code || r.Cause == nil || *r.Cause != want.cause || r.ProcessID == "" {
					t.Fatal(engine.driver, name, string(data))
				}
				outputs = append(outputs, string(data), s.run("events", "--process", r.ProcessID, "--json"), s.run("trace", name))
			}
			// Every place that shows the code shows the cause beside it.
			var p string
			for _, q := range s.registry().Processes {
				if q.RequestID == "missing" {
					if q.Failure != missing.code || q.Cause == nil || *q.Cause != missing.cause {
						t.Fatal(engine.driver, q)
					}
					p = q.ID
				}
			}
			contains(t, s.run("events", "--process", p, "--json"), `"error":"invalid_result","cause":{"reason":"missing","path":"/verdict"}`)
			contains(t, s.run("events", "--process", p), "error=invalid_result cause=missing path=/verdict")
			var stats bytes.Buffer
			if err := json.Compact(&stats, []byte(s.run("stats", "--details", "--json"))); err != nil {
				t.Fatal(err)
			}
			contains(t, stats.String(), `"failure":"invalid_result","cause":{"reason":"missing","path":"/verdict"}`)
			for _, out := range []string{s.run("process", "inspect", p), s.run("history", "chat")} {
				var flat bytes.Buffer
				if err := json.Compact(&flat, []byte(out)); err != nil {
					t.Fatal(err)
				}
				contains(t, flat.String(), `"failure":"invalid_result","cause":{"reason":"missing","path":"/verdict"}`)
				outputs = append(outputs, out)
			}
			contains(t, s.run("stats", "chat"), "error=invalid_result cause=missing path=/verdict")
			contains(t, s.run("trace", "missing"), "error=invalid_result cause=missing path=/verdict")
			outputs = append(outputs, s.run("stats", "--details", "--json"), s.run("stats", "chat"), s.run("logs", "chat"))
			for _, out := range outputs {
				if strings.Contains(out, "marker") {
					t.Fatal(engine.driver, "answer text in", out)
				}
			}
			// What the engine said about its failure reaches only the
			// operator's file that trace names, never an application.
			contains(t, s.engineOutput("event"), "engine-words in its error event", "engine-words on stderr for event")
			contains(t, s.engineOutput("broke"), "engine-words on stderr for broke")
			for _, out := range append(outputs, s.run("trace", "event", "--json")) {
				if strings.Contains(out, "engine-words") {
					t.Fatal(engine.driver, "engine words in", out)
				}
			}
			s.checkPrivate()
		})
	}
}

// engineOutput reads the private file that manager trace names for a
// failed request: the engine's own words, kept in the Manager home.
func (s sandbox) engineOutput(request string) string {
	s.t.Helper()
	m := regexp.MustCompile(`engine_output=(\S+)`).FindStringSubmatch(s.run("trace", request))
	if m == nil {
		s.t.Fatal("trace names no engine output for", request)
	}
	home, err := filepath.EvalSymlinks(s.home)
	path, problem := filepath.EvalSymlinks(m[1])
	info, issue := os.Lstat(m[1])
	if err != nil || problem != nil || issue != nil || !strings.HasPrefix(path, home+"/") || info.Mode().Perm() != 0600 {
		s.t.Fatal("engine output is not private to the Manager home", m[1], err, problem, issue)
	}
	data, err := os.ReadFile(m[1])
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}

// A call that Manager's tool server fails names the tool and Manager's own
// word for that call, on both engines: list's arguments do not fit it, and
// send names no reachable teammate. A later call that only the engine
// failed reads unreported, never the earlier call's word.
// Verifies: F1.7.
func TestToolFailureCause(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "provider")
	if out, err := exec.Command("go", "build", "-o", exe, "./testdata/permission").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, engine := range []struct{ driver, model string }{
		{"docker-agent", "openai/gpt-5"},
		{"claude", "anthropic/claude-sonnet-4-5"},
	} {
		t.Run(engine.driver, func(t *testing.T) {
			if engine.driver == "claude" {
				testenv.NeedUserName(t)
			}
			s := newSandbox(t)
			doc := strings.Replace(messageTeam, "actors:\n", "actors:\n  runner: {identity: app, role: builder, agentfile: Runner, connection: work, networks: [team]}\n", 1)
			write(t, filepath.Join(s.dir, "Runner"), "version: 1\ndriver: docker-agent\nmodel: "+engine.model+"\npermissions: [mcp.call]\nmcp: {manager: [list, send]}\n")
			messageSetup(s, doc)
			write(t, s.run("connection", "path"), fmt.Sprintf(`version: 3
accounts:
  main: {provider: %s, driver: %s, executable: %q, config_dir: %q}
connections:
  work: {actor: runner, identity: app, role: builder, accounts: [main], networks: [team], mcp: {manager: [list, send]}}
`, providerOf(engine.model), engine.driver, exe, realDir(t)))
			// A later call of a tool that only the engine failed does not read
			// as an earlier call the server failed.
			for _, tc := range []struct{ prompt, tool, reason string }{
				{"list", "list", "invalid_arguments"}, {"send", "send", "unavailable"}, {"stale", "list", "unreported"},
			} {
				r := s.task("runner", fmt.Sprintf(`{"version":1,"request_id":%q,"input":{"prompt":"tool error fixture %s"}}`, tc.prompt, tc.prompt), false)
				if want := (driver.Cause{Reason: tc.reason, Tool: "manager." + tc.tool}); r.Error != "tool_failed" || r.Cause == nil || *r.Cause != want {
					t.Fatal(engine.driver, r)
				}
			}
			for _, p := range s.registry().Processes {
				if p.ToolFailures != nil {
					t.Fatal(engine.driver, "a tool failure outlived its run", p.ToolFailures)
				}
			}
			s.checkPrivate()
		})
	}
}
