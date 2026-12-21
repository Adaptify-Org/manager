// A local Edda desk. Run from the Manager root. No installed team, chat,
// model credentials or background service is needed.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"manager/agent"
	"manager/runtime"
)

const desk = "knowledge/experiments/edda-actors"
const experiments = "knowledge/experiments/collaboration/"

// A closed set: neither the user's question nor links in a document select
// filesystem paths. Both Actors see the same version of these records.
var sources = []string{
	"knowledge/decisions/lazy-swarm.md",
	experiments + "manager-board.md", experiments + "manager-board-events.json",
	experiments + "commitments.md", experiments + "realtime.md", experiments + "discovery.md",
	"internal/board/focus.go", "internal/board/focus_test.go",
}

func snapshot() ([]byte, error) { return records(sources) }

func records(paths []string) ([]byte, error) {
	root, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	docs := map[string]string{}
	for _, id := range paths {
		info, err := root.Lstat(id)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("expected a regular source: %s", id)
		}
		f, err := root.Open(id)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		f.Close()
		if err != nil || len(data) > 1<<20 {
			return nil, fmt.Errorf("cannot read %s within 1 MiB", id)
		}
		docs[id] = string(data)
	}
	return json.Marshal(docs)
}

func team(roles map[string]string) agent.Team {
	t := agent.NewTeam()
	t.Networks["desk"] = agent.Network{Services: []string{"manager"}}
	for name, brief := range roles {
		t.Identities[name] = struct{}{}
		t.Assignments[name] = []string{name}
		t.Roles[name] = agent.Role{Brief: brief, Permissions: []string{"mcp.call"}}
		t.Actors[name] = agent.Actor{Identity: name, Role: name, Agentfile: "Desk", Networks: []string{"desk"}, Agent: agent.Agentfile{Version: 1, Driver: "mcp", Permissions: []string{"mcp.call"}, MCP: map[string][]string{"manager": {"list", "send"}}}}
	}
	return t
}

func recap(ctx context.Context, question string) (string, error) {
	if len(question) > 256 || strings.IndexFunc(question, unicode.IsControl) >= 0 {
		return "", errors.New("use a single-line question up to 256 bytes")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return "", err
	}
	edda := os.Getenv("EDDA_DIR")
	if edda == "" {
		edda = "../edda"
	}
	lib, err := filepath.Abs(filepath.Join(edda, "tools/verification"))
	if err != nil {
		return "", err
	}
	api := filepath.Join(lib, "workspace.js")
	if _, err = os.Stat(api); err != nil {
		return "", errors.New("set EDDA_DIR to a trusted Edda development tree with tools/verification/workspace.js")
	}
	worker, err := filepath.Abs(filepath.Join(desk, "desk.mjs"))
	if err != nil {
		return "", err
	}
	data, err := snapshot()
	if err != nil {
		return "", err
	}
	results, err := delegate(ctx, question, []string{"map", "evidence"}, map[string]string{"reader": "Request a project recap", "map": "Trace linked branches and search passages", "evidence": "Check the recorded contributions against referenced sources"}, func(ctx context.Context, role, q string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, node, "--permission", "--allow-fs-read="+lib, "--allow-fs-read="+worker, worker, api, role, q)
		cmd.Stdin = bytes.NewReader(data)
		return cmd
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("[map]\n%s\n\n[evidence]\n%s", results["map"], results["evidence"]), nil
}

func delegate(ctx context.Context, question string, jobs []string, roles map[string]string, command func(context.Context, string, string) *exec.Cmd) (map[string]string, error) {
	// Keep socket names below Unix path limits and never use the user's registry.
	home, err := os.MkdirTemp("/tmp", "edda-desk-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	host, err := runtime.Open(home, exe)
	if err != nil {
		return nil, err
	}
	rev, err := host.Apply(agent.Compose{Version: 1, Team: team(roles)}, nil)
	if err != nil {
		return nil, err
	}

	for _, role := range jobs {
		helper, err := host.AttachPartner(ctx, role, rev, func(ctx context.Context, from, q string) (string, error) {
			if from != "reader" || q != question {
				return "", errors.New("unexpected request")
			}
			cmd := command(ctx, role, q)
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home}
			cmd.Stderr = os.Stderr
			out, err := cmd.Output()
			return strings.TrimSpace(string(out)), err
		})
		if err != nil {
			return nil, err
		}
		defer helper.Close()
	}
	reader, err := host.AttachPartner(ctx, "reader", rev, func(context.Context, string, string) (string, error) { return "", errors.New("not a worker") })
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	type result struct {
		index int
		text  string
		err   error
	}
	answers := make(chan result, len(jobs))
	for i, name := range jobs {
		go func() {
			input, _ := json.Marshal(map[string]string{"actor": name, "message": question})
			text, err := reader.Call(ctx, "send", string(input))
			answers <- result{i, text, err}
		}()
	}
	output := make(map[string]string, len(jobs))
	var failed error
	for range jobs {
		r := <-answers
		if r.err != nil {
			failed = fmt.Errorf("%s: %w", jobs[r.index], r.err)
			continue
		}
		output[jobs[r.index]] = strings.Map(func(c rune) rune {
			if c != '\n' && !unicode.IsPrint(c) {
				return '�'
			}
			return c
		}, r.text)
	}
	if failed != nil {
		return nil, failed
	}
	return output, nil
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--steward" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := steward(ctx, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--contribute" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := contribute(ctx, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--blind" {
		if err := blind(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	q := strings.TrimSpace(strings.Join(os.Args[1:], " "))
	if q == "" {
		q = "changing focus"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	text, err := recap(ctx, q)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(text)
}
