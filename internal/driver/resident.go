package driver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"manager/agent"
)

// Resident owns a private Docker Agent API. It has no history or task grants
// of its own. Only the supervising worker can hand out its socket location.
// Satisfies: S1.3.2, F1.9.
type Resident struct {
	Dir     string
	Binding string
	Done    <-chan struct{}
	cancel  context.CancelFunc
	failed  atomic.Bool
}

var unavailable = errors.New("agent_unavailable")

// Bind the endpoint to the approved profile. Detect executable replacement or
// env-file rotation without reading provider secrets into Manager.
func (c connection) binding() string {
	env, err := c.envFile()
	if err != nil {
		return ""
	}
	material, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	hash := sha256.New()
	hash.Write(material)
	for _, path := range []string{c.Executable, env} {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return ""
		}
		stat := info.Sys().(*syscall.Stat_t)
		if json.NewEncoder(hash).Encode([]any{stat.Dev, stat.Ino, info.Size(), info.ModTime().UnixNano()}) != nil {
			return ""
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func (t *Task) Binding() string { return t.profile.binding() }

// An online Agent keeps the instruction its teams were written with at start,
// so a changed instruction needs a restart, as a changed profile does. So
// does compaction, which is off for a task that continues from its notes.
func (c connection) agentBinding() string {
	policy := instruction
	if c.continues() {
		policy += "\nsession_compaction: false"
	}
	return teamsBinding(c.binding(), policy)
}

// continues reports whether this Actor's tasks may carry on through
// continue. Every other Actor keeps its teams and binding.
func (c connection) continues() bool { return c.notes }

// notebook holds for the Actors whose tasks start on notes: a model Actor
// granted a saved shell, as Shell requires.
func notebook(c connection, a agent.Actor) bool {
	return c.Shell != nil && c.Shell.Persist && a.Agent.ModelTask() && len(a.Networks) != 0 && slices.Contains(a.Agent.MCP["manager"], "shell")
}

func teamsBinding(binding, policy string) string {
	if binding == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(binding + "\n" + policy))
	return hex.EncodeToString(sum[:])
}

// AgentBinding is the binding an online Agent must have been started with.
func (t *Task) AgentBinding() string { return t.profile.agentBinding() }

// ResidentBinding checks private configuration without launching a model.
func ResidentBinding(home, name string, a agent.Actor) string {
	c, err := load(home, name, a)
	if err != nil {
		return ""
	}
	return c.agentBinding()
}

// Docker Agent loads a fixed set of teams at startup. A delegated question
// has no tools, a review only shell, and board needs a scoped workspace.
// Each team still launches Manager MCP in the request's own working directory.
func (t *Task) teamName() string {
	tools := t.MCP.Tools
	prefix, suffix := "", ""
	if t.Engine != "" {
		prefix = t.Engine + "-"
	}
	if slices.Contains(tools, "continue") {
		suffix = "-continue"
	}
	switch {
	case len(tools) == 0:
		return prefix + "plain"
	case len(tools) == 1 && tools[0] == "shell":
		return prefix + "review"
	case slices.Contains(tools, "board"):
		return prefix + "scoped" + suffix
	default:
		return prefix + "tools" + suffix
	}
}

func (c connection) writeTeams(dir string, m MCP) ([]string, error) {
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	var names []string
	variants := [][]string{nil, m.Tools}
	if slices.Contains(m.Tools, "board") {
		variants = append(variants, slices.DeleteFunc(slices.Clone(m.Tools), func(name string) bool { return name == "board" }))
	}
	if c.continues() && slices.Contains(m.Tools, "shell") {
		for _, tools := range variants[1:] {
			variants = append(variants, append(slices.Clone(tools), "continue"))
		}
	}
	if slices.Contains(m.Tools, "shell") {
		variants = append(variants, []string{"shell"})
	}
	for _, alias := range c.aliases() {
		for _, tools := range variants {
			m.Tools = tools
			task := Task{profile: c, Engine: alias, MCP: m}
			name := task.teamName()
			if slices.Contains(names, name) {
				continue
			}
			data, err := task.agentConfig()
			if err != nil || os.WriteFile(filepath.Join(dir, name+".yaml"), data, 0600) != nil {
				return nil, unavailable
			}
			names = append(names, name)
		}
	}
	return names, nil
}

func Launch(parent context.Context, home, name string, a agent.Actor, m MCP) (*Resident, error) {
	c, err := load(home, name, a)
	if err != nil {
		return nil, err
	}
	if c.Driver == "claude" {
		return nil, errors.New("resident_unsupported")
	}
	dir, err := os.MkdirTemp("", "manager-agent-")
	if err != nil {
		return nil, unavailable
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	server := &Resident{Dir: dir, Binding: c.agentBinding(), Done: done, cancel: cancel}
	ready := false
	defer func() {
		if !ready {
			cancel()
			os.RemoveAll(dir)
		}
	}()
	teams := filepath.Join(dir, "teams")
	names, err := c.writeTeams(teams, m)
	if err != nil || server.Binding == "" {
		return nil, unavailable
	}
	args := []string{"serve", "api", "--listen", "unix://" + filepath.Join(dir, "agent.sock"), "--session-db", ":memory:", "--session-workingdir-root", dir}
	env, err := c.envFile()
	if err != nil {
		return nil, err
	}
	if env != "" {
		args = append(args, "--env-from-file", env)
	}
	cmd := c.engine(ctx, dir, append(args, teams)...)
	if cmd.Start() != nil {
		return nil, unavailable
	}
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	start, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	for {
		var agents []struct{ Name string }
		if localJSON(start, dir, http.MethodGet, "/api/agents", nil, &agents) == nil && len(agents) == len(names) {
			ready = true
			for _, name := range names {
				if !slices.ContainsFunc(agents, func(item struct{ Name string }) bool { return item.Name == name }) {
					ready = false
					break
				}
			}
			if ready {
				return server, nil
			}
		}
		select {
		case <-done:
			return nil, unavailable
		case <-start.Done():
			cancel()
			<-done
			return nil, unavailable
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (s *Resident) Close() {
	s.cancel()
	<-s.Done
	_ = os.RemoveAll(s.Dir)
}

func (s *Resident) Healthy() bool {
	if s.failed.Load() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var result struct{ Status string }
	return localJSON(ctx, s.Dir, http.MethodGet, "/health", nil, &result) == nil && result.Status == "ok"
}

func localClient(dir string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", filepath.Join(dir, "agent.sock"))
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
