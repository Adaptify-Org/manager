// The protocol fixture launches the real Manager MCP server supplied on the
// Docker Agent team document, or in the Claude CLI's flags when Manager
// starts it on a claude account. It needs no credentials and never calls a
// model.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// served returns the tool's own answer. Manager ends every result it
// serves to a model task with one separate meter line.
func served(res *mcp.CallToolResult) (string, bool) {
	if res == nil || res.IsError || len(res.Content) != 2 {
		return "", false
	}
	answer, ok := res.Content[0].(*mcp.TextContent)
	meter, metered := res.Content[1].(*mcp.TextContent)
	if !ok || !metered || !strings.HasPrefix(meter.Text, "Manager meter: ") {
		return "", false
	}
	return answer.Text, true
}

// hold locks a development copy, as a tool server that outlives its run
// would, and leaves a detached process holding it until release appears.
func hold(lock, release string) bool {
	f, err := os.OpenFile(lock, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	// Manager's own tool server lets go of the copy as it exits.
	for i := 0; syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; i++ {
		if i == 200 {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	cmd := exec.Command("/bin/sh", "-c", `i=0; while test ! -e "$1" && test $i -lt 400; do sleep 0.05; i=$((i+1)); done`, "hold", release)
	cmd.ExtraFiles = []*os.File{f}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start() == nil
}

type server struct {
	Command string
	Args    []string
	Tools   []string
}

// claude reads the flags Manager gives the Claude CLI: one Manager server in
// --mcp-config and its tools after --allowedTools. It returns the CLI's
// stream-json lines: the first event lists exactly those tools, and the
// CLI's StructuredOutput tool first with --json-schema, whose call carries
// the answer as {"reply": answer} to the result's structured_output.
func claude(args []string) (sets []server, start, call, answered, say string, finish func(string)) {
	flag := func(name string) string {
		i := slices.Index(args, name)
		if i < 0 || i+1 >= len(args) {
			os.Exit(2)
		}
		return args[i+1]
	}
	var config struct{ MCPServers map[string]server }
	if json.Unmarshal([]byte(flag("--mcp-config")), &config) != nil {
		os.Exit(2)
	}
	names, servers := []string{}, []map[string]string{}
	if s, ok := config.MCPServers["manager"]; ok {
		i := slices.Index(args, "--allowedTools")
		if i < 0 {
			os.Exit(2)
		}
		names = args[i+1:]
		for _, name := range names {
			s.Tools = append(s.Tools, strings.TrimPrefix(name, "mcp__manager__"))
		}
		sets, servers = []server{s}, []map[string]string{{"name": "manager", "status": "connected"}}
	}
	session := flag("--session-id")
	shaped, listed := slices.Contains(args, "--json-schema"), names
	if shaped {
		listed = append([]string{"StructuredOutput"}, names...)
	}
	first, _ := json.Marshal(map[string]any{"type": "system", "subtype": "init", "session_id": session, "tools": listed,
		"mcp_servers": servers, "permissionMode": "dontAsk", "model": flag("--model")})
	return sets, string(first),
		`{"type":"assistant","session_id":"` + session + `","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"mcp__manager__%s","input":{}}]}}`,
		`{"type":"user","session_id":"` + session + `","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"private"}]}}`,
		`{"type":"stream_event","session_id":"` + session + `","event":{"delta":{"type":"text_delta","text":%q}}}`,
		func(answer string) {
			output := ""
			if shaped {
				object, _ := json.Marshal(map[string]string{"reply": answer})
				fmt.Printf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"tool_use","id":"shape","name":"StructuredOutput","input":%s}]}}`+"\n", session, object)
				fmt.Printf(`{"type":"user","session_id":%q,"message":{"content":[{"type":"tool_result","tool_use_id":"shape","content":"Structured output provided successfully"}]}}`+"\n", session)
				output = `,"structured_output":` + string(object)
			}
			fmt.Printf(`{"type":"result","subtype":"success","session_id":%q,"result":%q%s,"usage":{"input_tokens":11,"output_tokens":4}}`+"\n", session, answer, output)
		}
}

func main() {
	args := os.Args[1:]
	// Each start is counted, so a test sees which refusals come before any.
	if count, err := os.OpenFile(filepath.Join(os.Getenv("DOCKER_AGENT_DATA_DIR")+os.Getenv("CLAUDE_CONFIG_DIR"), "started"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600); err == nil {
		fmt.Fprintln(count, args[0])
		count.Close()
	}
	if args[0] == "version" {
		return
	}
	if args[0] == "auth" {
		fmt.Println(`{"loggedIn": true}`)
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	tool := "request"
	handoff := strings.Contains(string(data), "handoff fixture")
	long := strings.Contains(string(data), "stop long command")
	parallel := strings.Contains(string(data), "parallel shell fixture")
	if strings.Contains(string(data), "run scratch check") || strings.Contains(string(data), "attach sdk") || handoff || long || parallel {
		tool = "shell"
	} else if strings.Contains(string(data), "inspect workspace") {
		tool = "workspace"
	} else if strings.Contains(string(data), "read file") {
		tool = "read"
	} else if strings.Contains(string(data), "show meter") {
		tool = "list"
	} else if strings.Contains(string(data), "continue fixture") {
		tool = "continue"
	}
	start, call, answered := `{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}`,
		`{"type":"tool_call","tool_call":{"id":"a","function":{"name":"%s"}}}`,
		`{"type":"tool_call_response","tool_call_id":"a","result":{"output":"private"}}`
	say := `{"type":"agent_choice","content":%q}`
	finish := func(answer string) {
		fmt.Printf(`{"type":"agent_choice","content":%q}`+"\n", answer)
		fmt.Println(`{"type":"token_usage","usage":{"last_message":{"input_tokens":11,"output_tokens":4}}}`)
		fmt.Println(`{"type":"stream_stopped","reason":"normal","finish_reason":"stop","session_id":"01234567-abcd-1234-dead-0123456789ab"}`)
	}
	var sets []server
	var allow []string
	if args[0] == "-p" {
		sets, start, call, answered, say, finish = claude(args)
		if len(sets) == 1 {
			allow = sets[0].Tools
		}
		// The CLI's own compaction is off exactly where continue is offered.
		if (os.Getenv("DISABLE_AUTO_COMPACT") == "1") != slices.Contains(allow, "continue") {
			os.Exit(24)
		}
	} else {
		cfg, err := os.ReadFile(args[len(args)-2])
		var doc struct {
			Agents      map[string]struct{ Toolsets []server }
			Permissions struct{ Allow []string }
		}
		if err != nil || json.Unmarshal(cfg, &doc) != nil {
			os.Exit(2)
		}
		sets, allow = doc.Agents["root"].Toolsets, doc.Permissions.Allow
		// Docker Agent's compaction is off exactly where continue is offered.
		if strings.Contains(string(cfg), `"session_compaction":false`) != slices.Contains(allow, "continue") {
			os.Exit(24)
		}
	}
	fmt.Println(start)
	if strings.Contains(string(data), "skip handoff fixture") {
		finish("looks good")
		return
	}
	if len(sets) == 0 && strings.Contains(string(data), "check direct review") {
		finish("direct review")
		return
	}
	if len(sets) == 0 && strings.Contains(string(data), "from Actor project-runner.") {
		finish("secret review")
		return
	}
	if len(sets) != 1 || !slices.Equal(allow, sets[0].Tools) ||
		!slices.Contains(sets[0].Tools, tool) || slices.Contains(sets[0].Tools, "send") {
		os.Exit(3)
	}
	s := sets[0]
	if tool == "continue" {
		// Text before a continue call stays a preview.
		fmt.Printf(say+"\n", "Saving notes. ")
	}
	fmt.Printf(call+"\n", tool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	manager := exec.CommandContext(ctx, s.Command, s.Args...)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: manager}, nil)
	if err != nil {
		os.Exit(4)
	}
	if tool == "continue" {
		// Run 1 ends on its notes and run 2 replies from them. Forever
		// continues until Manager ends the chain, or until run 10 when held,
		// which waits there. Only the prompt asks for it, since the notes it
		// leaves reach later tasks' input too.
		call := func(name, command string) string {
			args := map[string]string{}
			if name == "shell" {
				args["command"] = command
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			if err != nil || res.IsError || len(res.Content) == 0 {
				os.Exit(20)
			}
			return res.Content[0].(*mcp.TextContent).Text
		}
		answer := "final reply"
		switch {
		case strings.Contains(string(data), "held in run 10") && strings.Contains(string(data), "This is run 10 of the same task"):
			time.Sleep(time.Minute)
			os.Exit(23)
		case strings.Contains(string(data), "continue fixture forever"):
			call("shell", "echo forever >$HOME/MEMORY.md")
			answer = call("continue", "")
		case !strings.Contains(string(data), "This is run 2 of the same task"):
			if call("shell", "rm -f $HOME/MEMORY.md") != "exit=0\n" || !strings.HasPrefix(call("continue", ""), "Not continued: Manager found no") ||
				call("shell", "printf private-notes-5150 >$HOME/MEMORY.md; exit 3") != "exit=3\n" ||
				!strings.HasPrefix(call("continue", ""), "Kept your workspace and notes.") || !strings.HasPrefix(call("shell", "echo late"), "Refused: this run is ending") {
				os.Exit(21)
			}
			answer = "discarded-reply-8812"
		case !strings.Contains(string(data), "private-notes-5150"):
			os.Exit(22)
		default:
			// The fresh run works on in the same workspace.
			if call("shell", "echo run-2 >chained") != "exit=0\n" {
				os.Exit(26)
			}
		}
		cs.Close()
		if args[0] == "-p" {
			// The CLI's heartbeats for a call of 30 and 60 seconds.
			session := args[slices.Index(args, "--session-id")+1]
			for _, s := range []int{30, 60} {
				fmt.Printf(`{"type":"tool_progress","tool_use_id":"a-heartbeat-%d","tool_name":"mcp__manager__%s","parent_tool_use_id":"a","elapsed_time_seconds":%d,"heartbeat":true,"session_id":%q}`+"\n", s, tool, s, session)
			}
		}
		fmt.Println(answered)
		if args[0] == "-p" {
			// The CLI streams the reply before its result.
			fmt.Printf(say+"\n", answer)
		}
		finish(answer)
		return
	}
	if long {
		// Name Manager's tool server for the test, then start a development
		// command that only a stop ends. Its pid leads its process group.
		pid := []byte(strconv.Itoa(manager.Process.Pid))
		login := os.Getenv("DOCKER_AGENT_DATA_DIR") + os.Getenv("CLAUDE_CONFIG_DIR")
		if os.WriteFile(filepath.Join(login, "server"), pid, 0600) != nil {
			os.Exit(17)
		}
		// The sandbox reads neither the engine's login folder and HOME nor
		// Manager's private host file, and the command holds no descriptor
		// beyond the standard three: the engine's lease stays outside.
		probe := fmt.Sprintf("for n in 3 4 5 6 7 8 9; do test ! -e /dev/fd/$n || exit 9; done; { ! cat %q && ! ls %q && ! ls %q && ! cat %q; } 2>/dev/null", filepath.Join(login, "server"), login,
			os.Getenv("HOME"), filepath.Join(s.Args[1], "connections.yaml"))
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": probe}})
		if answer, ok := served(res); err != nil || !ok || answer != "exit=0\n" {
			os.Exit(19)
		}
		// A second call sent while the long command runs waits its turn. The
		// stop must end it before its command runs.
		go cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": "echo $$ >$HOME/command; exec sleep 600"}})
		command := filepath.Join(s.Args[1], "workspaces", "*.dev", "home", "command")
		for found, _ := filepath.Glob(command); len(found) == 0; found, _ = filepath.Glob(command) {
			if ctx.Err() != nil {
				os.Exit(27)
			}
			time.Sleep(20 * time.Millisecond)
		}
		cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": "touch $HOME/after"}})
		os.Exit(18)
	}
	if parallel {
		// A model sends two shell calls in one turn. Each holds the shell
		// alone for a second and gets its own whole answer.
		answers := make(chan string, 2)
		for _, word := range []string{"one", "two"} {
			go func() {
				res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{
					"command": "test ! -e running && touch running && sleep 1 && rm running && echo " + word}})
				answer, ok := served(res)
				if err != nil || !ok {
					answer = "failed"
				}
				answers <- answer
			}()
		}
		got := []string{<-answers, <-answers}
		slices.Sort(got)
		cs.Close()
		if !slices.Equal(got, []string{"exit=0\none\n", "exit=0\ntwo\n"}) {
			os.Exit(28)
		}
		fmt.Println(answered)
		finish("parallel")
		return
	}
	if tool == "list" {
		// Report what the model saw before and after one model call.
		wait := func(want string) string {
			for ctx.Err() == nil {
				res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list", Arguments: map[string]string{}})
				if _, ok := served(res); err != nil || !ok {
					os.Exit(15)
				}
				if line := res.Content[1].(*mcp.TextContent).Text; strings.Contains(line, want) {
					return line
				}
				time.Sleep(20 * time.Millisecond)
			}
			os.Exit(16)
			return ""
		}
		before := wait(" left")
		fmt.Println(`{"type":"token_usage","usage":{"context_length":18234,"context_limit":200000,"cost":0.0412,"last_message":{"input_tokens":5000,"cached_input_tokens":36000,"output_tokens":500}}}`)
		after := wait("model call")
		cs.Close()
		fmt.Println(answered)
		finish(before + "\n" + after)
		return
	}
	input := map[string]string{"actor": "reviewer", "reason": "review", "message": "secret review"}
	if tool == "shell" && strings.Contains(string(data), "attach sdk") {
		call := func(in map[string]string) string {
			got, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: in})
			answer, ok := served(got)
			if err != nil || !ok {
				os.Exit(10)
			}
			return answer
		}
		ordinary := map[string]string{"command": `test "$PWD" = /repo && test ! -e /mnt/sdk && echo primary >from-runner`}
		if call(ordinary) != "exit=0\n" {
			os.Exit(11)
		}
		list, err := cs.ListTools(ctx, nil)
		described := false
		if err == nil {
			for _, entry := range list.Tools {
				if entry.Name == "shell" && strings.Contains(entry.Description, "sdk:") {
					described = true
				}
			}
		}
		if !described {
			os.Exit(12)
		}
		cmd := `set -e
test "$(ls /sys/class/net)" = lo
test "$(cat from-runner)" = primary
test "$(cat /mnt/sdk/version)" = fixture
if touch /mnt/sdk/.git/no 2>/dev/null; then exit 1; fi
`
		mode := "ro"
		if strings.Contains(string(data), "attach sdk rw") {
			mode = "rw"
			cmd += "echo edited >/mnt/sdk/edit\n"
		} else {
			cmd += "if touch /mnt/sdk/edit 2>/dev/null; then exit 1; fi\n"
		}
		result := call(map[string]string{"mount": "sdk:" + mode, "command": cmd + "echo verified >compared"})
		if call(ordinary) != "exit=0\n" {
			os.Exit(13)
		}
		cs.Close()
		fmt.Println(answered)
		if strings.Contains(result, "denied") {
			finish("declined")
		} else if result == "exit=0\n" {
			finish("received")
		} else {
			os.Exit(14)
		}
		return
	}
	if tool == "shell" {
		persist := strings.Contains(string(data), "saved workspace")
		// A saved workspace also offers continue, listed first.
		list, err := cs.ListTools(ctx, nil)
		if err != nil || len(list.Tools) == 0 || len(list.Tools) > 2 || list.Tools[0].Name != "shell" && list.Tools[0].Name != "continue" ||
			list.Tools[len(list.Tools)-1].Name != "shell" ||
			!handoff && strings.Contains(list.Tools[len(list.Tools)-1].Description, "untrusted handoff notes") != persist ||
			handoff != strings.Contains(list.Tools[len(list.Tools)-1].Description, "Each command starts at the repository root; there is no /work.") ||
			handoff != strings.Contains(list.Tools[len(list.Tools)-1].Description, "Longer output shows its start and end and names a file holding all of it, to read in parts. A command past its deadline or 8 MiB of output is stopped; the run continues.") {
			os.Exit(8)
		}
		// A development copy starts on its notes and offers continue; a
		// review copy has neither.
		review := strings.Contains(string(data), "git diff --cached")
		if handoff && (review == (len(list.Tools) == 2) || review == strings.Contains(string(data), `"memory":`)) {
			os.Exit(8)
		}
		command := "test ! -e note && test ! -e $HOME/MEMORY.md && printf private-shell-result >note"
		if persist {
			note := "private-handoff"
			for _, runner := range []string{"red", "blue"} {
				if strings.Contains(string(data), "runner "+runner) {
					note += "-" + runner
				}
			}
			command += " && printf " + note + " >$HOME/MEMORY.md"
			if strings.Contains(string(data), "resume saved workspace") {
				command = `test "$(cat $HOME/MEMORY.md)" = ` + note + " && test -f note"
			}
		}
		if handoff {
			command = `printf 'printf private-shell-result' >check.sh && git add check.sh && git commit -qm saved && printf new >untracked && echo private >$HOME/MEMORY.md && sh check.sh >note`
			if strings.Contains(string(data), "git diff --cached") {
				command = `test ! -e "$HOME/MEMORY.md" && test "$(git show :untracked)" = new && git diff --cached --check && sh check.sh >note`
			} else if strings.Contains(string(data), "second handoff fixture") {
				command = `test -f untracked && sh check.sh >note && echo second >second`
			}
			// Development and review commands start where the description says.
			command = `test "$(git rev-parse --show-toplevel)" = "$(pwd -P)" && ` + command
		}
		first, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]string{
			"command": command,
		}})
		if answer, ok := served(first); err != nil || !ok || answer != "exit=0\n" {
			os.Exit(7)
		}
		if handoff {
			// Output past 16 KiB answers with its start and end and a file that
			// the next command can read but not change, and the copy goes on.
			long, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]string{"command": "head -c 17000 /dev/zero | tr '\\0' x"}})
			answer, ok := served(long)
			_, note, _ := strings.Cut(answer, "x\n[Full output: ")
			path, _, found := strings.Cut(note, ", 17000 bytes, 1 line. Read parts of it")
			if err != nil || !ok || !strings.HasPrefix(answer, "exit=0\nxxx") || !strings.Contains(answer, "x\n[line 1, ") || !found || len(answer) > 16<<10 {
				os.Exit(25)
			}
			read, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]string{"command": "test \"$(wc -c <'" + path + "')\" -eq 17000 && ! (echo x >>'" + path + "') 2>/dev/null"}})
			if answer, ok := served(read); err != nil || !ok || answer != "exit=0\n" {
				os.Exit(26)
			}
		}
		input = map[string]string{"command": "cat note"}
	} else if tool == "read" {
		input = map[string]string{"path": "/workspace/README.md"}
	} else if tool == "workspace" {
		input = map[string]string{"path": "/workspace", "action": "search", "query": "secret review"}
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
	if strings.Contains(string(data), "attach live") {
		for res != nil && res.IsError && ctx.Err() == nil {
			time.Sleep(60 * time.Millisecond)
			res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
		}
	}
	cs.Close()
	if _, rest, ok := strings.Cut(string(data), "hold copy "); ok {
		var lock, release string
		if _, err := fmt.Sscanf(rest, "%s until %s", &lock, &release); err != nil || !hold(lock, release) {
			os.Exit(26)
		}
	}
	answer, ok := served(res)
	if err != nil || !ok {
		os.Exit(5)
	}
	if tool == "shell" && answer == "exit=0\nprivate-shell-result" {
		answer = "isolated"
		if strings.Contains(string(data), "Return pass only on evidence") {
			answer = `{"verdict":"pass","message":"isolated"}`
		}
	} else if tool == "workspace" && strings.Contains(answer, `"path":"/workspace/README.md","line":1`) && !strings.Contains(answer, "secret") {
		answer = "received"
	} else if (tool == "read" || tool == "workspace") && (strings.Contains(answer, "denied") || strings.Contains(answer, "revoked")) {
		answer = "declined"
	} else if strings.Contains(string(data), "deny this") && strings.Contains(answer, "denied") {
		answer = "declined"
	} else if answer == "secret review" {
		answer = "received"
	} else {
		os.Exit(6)
	}
	fmt.Println(answered)
	finish(answer)
}
