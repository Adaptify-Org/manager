// The protocol fixture launches the real Manager MCP server supplied on the
// provider command line. It needs no credentials and never calls a model.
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
	if args[0] == "login" || args[0] == "auth" {
		fmt.Println(`{"loggedIn":true}`)
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	tool := "request"
	handoff := strings.Contains(string(data), "handoff fixture")
	if strings.Contains(string(data), "run scratch check") || handoff {
		tool = "shell"
	} else if strings.Contains(string(data), "inspect workspace") {
		tool = "workspace"
	} else if strings.Contains(string(data), "read file") {
		tool = "read"
	}
	claude := args[0] == "-p"
	var s server
	var id string
	if claude {
		var cfg struct{ MCPServers map[string]server }
		json.Unmarshal([]byte(args[slices.Index(args, "--mcp-config")+1]), &cfg)
		s = cfg.MCPServers["manager"]
		id = args[slices.Index(args, "--session-id")+1]
		if !slices.Contains(args, "mcp__manager__"+tool) || slices.Contains(args, "mcp__manager__send") {
			os.Exit(3)
		}
		fmt.Printf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"mcp__manager__%s"}]}}`+"\n", tool)
	} else {
		for _, arg := range args {
			if cfg, ok := strings.CutPrefix(arg, "mcp_servers.manager={command="); ok {
				cmd, tail, _ := strings.Cut(cfg, ",args=")
				params, _, _ := strings.Cut(tail, ",required=")
				json.Unmarshal([]byte(cmd), &s.Command)
				json.Unmarshal([]byte(params), &s.Args)
				if !strings.Contains(tail, "tools."+tool+".approval_mode") || strings.Contains(tail, "tools.send.") {
					os.Exit(3)
				}
			}
		}
		fmt.Println(`{"type":"thread.started","thread_id":"01234567-abcd-1234-dead-0123456789ab"}`)
		fmt.Println(`{"type":"turn.started"}`)
		if strings.Contains(string(data), "skip handoff fixture") {
			fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"looks good"}}`)
			fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}`)
			return
		}
		if s.Command == "" && strings.Contains(string(data), "check direct review") {
			fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"direct review"}}`)
			fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}`)
			return
		}
		if s.Command == "" && strings.Contains(string(data), "from Actor project-runner.") {
			fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"secret review"}}`)
			fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}`)
			return
		}
		fmt.Printf(`{"type":"item.started","item":{"id":"a","type":"mcp_tool_call","server":"manager","tool":"%s"}}`+"\n", tool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: exec.CommandContext(ctx, s.Command, s.Args...)}, nil)
	if err != nil {
		os.Exit(4)
	}
	input := map[string]string{"actor": "reviewer", "reason": "review", "message": "secret review"}
	if tool == "shell" {
		persist := strings.Contains(string(data), "saved workspace")
		list, err := cs.ListTools(ctx, nil)
		if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "shell" ||
			!handoff && strings.Contains(list.Tools[0].Description, "MEMORY.md") != persist {
			os.Exit(8)
		}
		command := "test ! -e note && test ! -e MEMORY.md && printf private-shell-result >note"
		if persist {
			note := "private-handoff"
			for _, runner := range []string{"red", "blue"} {
				if strings.Contains(string(data), "runner "+runner) {
					note += "-" + runner
				}
			}
			command += " && printf " + note + " >MEMORY.md"
			if strings.Contains(string(data), "resume saved workspace") {
				command = `test "$(cat MEMORY.md)" = ` + note + " && test -f note"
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
		if err != nil || first.IsError || first.Content[0].(*mcp.TextContent).Text != "exit=0\n" {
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
	if err != nil || res.IsError || len(res.Content) != 1 {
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
	if claude {
		fmt.Println(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a"}]}}`)
		fmt.Printf(`{"type":"result","subtype":"success","session_id":%q,"result":%q}`+"\n", id, answer)
	} else {
		fmt.Printf(`{"type":"item.completed","item":{"id":"a","type":"mcp_tool_call","server":"manager","tool":"%s","status":"completed"}}`+"\n", tool)
		fmt.Printf(`{"type":"item.completed","item":{"type":"agent_message","text":%q}}`+"\n", answer)
		fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":11,"output_tokens":4}}`)
	}
}
