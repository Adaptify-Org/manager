// The protocol fixture launches the real Manager MCP server supplied on the
// Docker Agent team document. It needs no credentials and never calls a model.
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
	Tools   []string
}

func main() {
	args := os.Args[1:]
	if args[0] == "version" {
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	tool := "request"
	handoff := strings.Contains(string(data), "handoff fixture")
	if strings.Contains(string(data), "run scratch check") || strings.Contains(string(data), "attach sdk") || handoff {
		tool = "shell"
	} else if strings.Contains(string(data), "inspect workspace") {
		tool = "workspace"
	} else if strings.Contains(string(data), "read file") {
		tool = "read"
	}
	cfg, err := os.ReadFile(args[len(args)-2])
	var doc struct {
		Agents      map[string]struct{ Toolsets []server }
		Permissions struct{ Allow []string }
	}
	if err != nil || json.Unmarshal(cfg, &doc) != nil {
		os.Exit(2)
	}
	fmt.Println(`{"type":"stream_started","session_id":"01234567-abcd-1234-dead-0123456789ab"}`)
	finish := func(answer string) {
		fmt.Printf(`{"type":"agent_choice","content":%q}`+"\n", answer)
		fmt.Println(`{"type":"token_usage","usage":{"last_message":{"input_tokens":11,"output_tokens":4}}}`)
		fmt.Println(`{"type":"stream_stopped","reason":"normal","finish_reason":"stop","session_id":"01234567-abcd-1234-dead-0123456789ab"}`)
	}
	if strings.Contains(string(data), "skip handoff fixture") {
		finish("looks good")
		return
	}
	sets := doc.Agents["root"].Toolsets
	if len(sets) == 0 && strings.Contains(string(data), "check direct review") {
		finish("direct review")
		return
	}
	if len(sets) == 0 && strings.Contains(string(data), "from Actor project-runner.") {
		finish("secret review")
		return
	}
	if len(sets) != 1 || !slices.Equal(doc.Permissions.Allow, sets[0].Tools) ||
		!slices.Contains(sets[0].Tools, tool) || slices.Contains(sets[0].Tools, "send") {
		os.Exit(3)
	}
	s := sets[0]
	fmt.Printf(`{"type":"tool_call","tool_call":{"id":"a","function":{"name":"%s"}}}`+"\n", tool)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: exec.CommandContext(ctx, s.Command, s.Args...)}, nil)
	if err != nil {
		os.Exit(4)
	}
	input := map[string]string{"actor": "reviewer", "reason": "review", "message": "secret review"}
	if tool == "shell" && strings.Contains(string(data), "attach sdk") {
		call := func(in map[string]string) string {
			got, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "shell", Arguments: in})
			if err != nil || got.IsError || !shellReply(got) {
				os.Exit(10)
			}
			return got.Content[0].(*mcp.TextContent).Text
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
		fmt.Println(`{"type":"tool_call_response","tool_call_id":"a","result":{"output":"private"}}`)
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
		list, err := cs.ListTools(ctx, nil)
		if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "shell" ||
			!handoff && strings.Contains(list.Tools[0].Description, "MEMORY.md") != persist {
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
		}
		first, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]string{
			"command": command,
		}})
		if err != nil || first.IsError || !shellReply(first) || first.Content[0].(*mcp.TextContent).Text != "exit=0\n" {
			os.Exit(7)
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
	if err != nil || res.IsError || (tool == "shell" && !shellReply(res)) || (tool != "shell" && len(res.Content) != 1) {
		os.Exit(5)
	}
	answer := res.Content[0].(*mcp.TextContent).Text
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
	fmt.Println(`{"type":"tool_call_response","tool_call_id":"a","result":{"output":"private"}}`)
	finish(answer)
}

func shellReply(result *mcp.CallToolResult) bool {
	return len(result.Content) == 1 || len(result.Content) == 2 && strings.HasPrefix(result.Content[1].(*mcp.TextContent).Text, "[Manager: ")
}
