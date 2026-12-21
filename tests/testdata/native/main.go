// A native author and reviewer that use the real Manager MCP server offline.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type server struct {
	Command string
	Args    []string
}

func main() {
	args := os.Args[1:]
	if args[0] == "--version" {
		return
	}
	input, _ := io.ReadAll(os.Stdin)
	split := slices.Contains(args, "mcp__manager__split")
	var s server
	claude := args[0] == "-p"
	publish := !claude && strings.Contains(string(input), "publish fixture")
	if claude {
		var config struct{ MCPServers map[string]server }
		i := slices.Index(args, "--mcp-config")
		if i < 0 || json.Unmarshal([]byte(args[i+1]), &config) != nil || !slices.Contains(args, "mcp__manager__shell") {
			os.Exit(2)
		}
		s = config.MCPServers["manager"]
	} else {
		for _, arg := range args {
			k, v, _ := strings.Cut(arg, "=")
			switch k {
			case "mcp_servers.manager.command":
				json.Unmarshal([]byte(v), &s.Command)
			case "mcp_servers.manager.args":
				json.Unmarshal([]byte(v), &s.Args)
			}
		}
		if (!publish && !slices.Contains(args, `mcp_servers.manager.enabled_tools=["shell"]`)) || !slices.Contains(args, `mcp_servers.manager.tools.shell.approval_mode="approve"`) {
			os.Exit(3)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := mcp.NewClient(&mcp.Implementation{Name: "native", Version: "1"}, nil)
	session, err := c.Connect(ctx, &mcp.CommandTransport{Command: exec.CommandContext(ctx, s.Command, s.Args...)}, nil)
	if err != nil {
		os.Exit(4)
	}
	list, err := session.ListTools(ctx, nil)
	if err != nil || !claude && !publish && (len(list.Tools) != 1 || list.Tools[0].Name != "shell") {
		os.Exit(5)
	}
	script := `test ! -e "$HOME/MEMORY.md" && test "$(git show :new)" = evidence && git diff --cached --check && echo disposable >new`
	if claude {
		script = `echo private >"$HOME/MEMORY.md" && echo evidence >new`
	}
	if !claude && strings.Contains(string(input), "S1.21.6") {
		script = `test ! -e "$HOME/MEMORY.md" && test "$(git show :new)" = evidence && grep -q S1.21.6 knowledge/index.md && echo addition >>new && echo contribution >child`
	}
	if claude && split {
		script += ` && mkdir -p knowledge && echo S1.21.6 >knowledge/index.md && echo '// Satisfies: S1.21.6.' >match.sh && mkdir -p knowledge/spec && echo '- S1.21.6 Keep the patch isolated.' >knowledge/spec/check.md && mkdir -p .agents/skills/check && printf 'Related: match.sh\nCompare staged results first.\n' >.agents/skills/check/SKILL.md`
	}
	var res *mcp.CallToolResult
	if publish {
		q, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "board", Arguments: map[string]string{"need": "Who can check the baseline?"}})
		if e != nil || q.IsError {
			os.Exit(12)
		}
		res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "board", Arguments: map[string]string{"finding": "Check the delta, not the baseline"}})
	} else {
		res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": script}})
	}
	if split && strings.Contains(string(input), "split fixture") {
		view, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "board", Arguments: map[string]string{"map": "match"}})
		if e != nil || view.IsError || !single(view) {
			os.Exit(10)
		}
		data := view.Content[0].(*mcp.TextContent).Text
		for _, want := range []string{`"actor":"codex"`, "Who can check the baseline?", "Check the delta, not the baseline", `"files":["match.sh"]`, "Keep the patch isolated.", "knowledge/index.md:1", `.agents/skills/check/SKILL.md`} {
			if !strings.Contains(data, want) {
				os.Exit(11)
			}
		}
		if strings.Contains(data, "Compare staged") {
			os.Exit(13)
		}
		found, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "board", Arguments: map[string]string{"find": "staged results"}})
		if e != nil || found.IsError || !single(found) || !strings.Contains(found.Content[0].(*mcp.TextContent).Text, "Compare staged results first.") {
			os.Exit(14)
		}
		call := func() (*mcp.CallToolResult, error) {
			return session.CallTool(ctx, &mcp.CallToolParams{Name: "split", Arguments: map[string]string{"goal": "Read S1.21.6 in knowledge/index.md and contribute"}})
		}
		out, err := call()
		var answer struct{ Patch, Reply string }
		if err != nil || out.IsError || json.Unmarshal([]byte(out.Content[0].(*mcp.TextContent).Text), &answer) != nil || answer.Reply != "verified" || !strings.HasPrefix(answer.Patch, "$HOME/split-") {
			os.Exit(7)
		}
		if again, err := call(); err == nil && !again.IsError {
			os.Exit(8)
		}
		script = `test ! -e child && test "$(cat new)" = evidence && git apply --check "` + answer.Patch + `" && git apply "` + answer.Patch + `" && grep -q addition new && grep -q contribution child`
		res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: map[string]string{"command": script}})
		if err != nil || res.IsError || res.Content[0].(*mcp.TextContent).Text != "exit=0\n" {
			os.Exit(9)
		}
	}
	session.Close()
	if err != nil || res.IsError || !publish && res.Content[0].(*mcp.TextContent).Text != "exit=0\n" {
		os.Exit(6)
	}
	if claude {
		tools := []string{"mcp__manager__inbox", "mcp__manager__board", "mcp__manager__shell"}
		if split {
			tools = append(tools, "mcp__manager__split")
		}
		init, _ := json.Marshal(map[string]any{"type": "system", "subtype": "init", "session_id": "01234567-abcd-1234-dead-0123456789ab", "tools": tools})
		fmt.Println(string(init))
		fmt.Println(`{"type":"result","session_id":"01234567-abcd-1234-dead-0123456789ab","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"authored"}`)
	} else {
		fmt.Println(`{"type":"thread.started","thread_id":"01234567-abcd-1234-dead-0123456789ab"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"verified"}}
{"type":"turn.completed"}`)
	}
}

// single reports one answer, which Manager ends with its meter line when
// it serves a model task.
func single(res *mcp.CallToolResult) bool {
	if len(res.Content) == 2 {
		meter, ok := res.Content[1].(*mcp.TextContent)
		return ok && strings.HasPrefix(meter.Text, "Manager meter: ")
	}
	return len(res.Content) == 1
}
