package driver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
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
	// stderr keeps the end of the server's stderr, which a failed turn
	// copies for the operator. The server's turns share it.
	stderr tail
}

var unavailable = errors.New("agent_unavailable")

// LocalWait bounds one call that makes the resident engine start, open or
// close a session. Each is local work that a healthy engine ends in well
// under a second, but a busy machine can delay it by seconds, and a failed
// close marks the engine failed until it restarts. So the bound is long:
// it only ends a call to an engine that hangs.
const LocalWait = 30 * time.Second

// Bind the endpoint to the approved profile. Detect executable replacement or
// env-file rotation without reading provider secrets into Manager. Every
// other approved account is bound the same way, so an edit to any account
// of the connection ends its sessions and its Agent kept online.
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
	if !stamp(hash, c.Executable, env) {
		return ""
	}
	for _, name := range slices.Sorted(maps.Keys(c.logins)) {
		if name == c.account {
			continue
		}
		login := c.logins[name]
		env, err := connection{ConfigDir: login.ConfigDir}.envFile()
		material, _ := json.Marshal([]any{name, login})
		hash.Write(material)
		if err != nil || !stamp(hash, login.Executable, env) {
			return ""
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// stamp adds each file's identity, size and change time to the hash.
func stamp(hash io.Writer, paths ...string) bool {
	for _, path := range paths {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return false
		}
		stat := info.Sys().(*syscall.Stat_t)
		if json.NewEncoder(hash).Encode([]any{stat.Dev, stat.Ino, info.Size(), info.ModTime().UnixNano()}) != nil {
			return false
		}
	}
	return true
}

func (t *Task) Binding() string { return t.profile.binding() }

// An online Agent keeps the instruction its teams were written with at start,
// so a changed instruction needs a restart, as a changed profile does. So
// does compaction, which is off for a task that starts on its notes.
// Tools are the Agent's granted Manager tools, as it starts with them.
func (c connection) agentBinding(tools []string) string {
	policy := c.runInstruction()
	if c.keepsNotes(tools) {
		policy += "\nsession_compaction: false"
	}
	return teamsBinding(c.binding(), policy)
}

// keepsNotes reports whether this Actor's tasks may start on its notes:
// its grant includes a saved shell. Every other Actor keeps its teams and
// binding.
func (c connection) keepsNotes(tools []string) bool {
	return c.Shell != nil && c.Shell.Persist && slices.Contains(tools, "shell")
}

func teamsBinding(binding, policy string) string {
	if binding == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(binding + "\n" + policy))
	return hex.EncodeToString(sum[:])
}

// AgentBinding is the binding an online Agent granted these Manager tools
// must have been started with.
func (t *Task) AgentBinding(tools []string) string { return t.profile.agentBinding(tools) }

// SessionBinding is the binding a chat session on this Actor records with
// its turns: the approved profile alone, without the online Agent's policy.
func SessionBinding(home, name string, a agent.Actor) string {
	c, err := load(home, name, a)
	if err != nil {
		return ""
	}
	return c.binding()
}

// ResidentBinding checks private configuration without launching a model.
func ResidentBinding(home, name string, a agent.Actor, tools []string) string {
	c, err := load(home, name, a)
	if err != nil {
		return ""
	}
	return c.agentBinding(tools)
}

// Docker Agent loads a fixed set of teams at startup, all on the Actor's
// own model. A delegated question has no tools, a review only shell, and
// board needs a scoped workspace. Each team still launches Manager MCP in
// the request's own working directory.
func (t *Task) teamName() string {
	tools := t.MCP.Tools
	suffix := ""
	if t.onNotes() {
		suffix = "-notes"
	}
	switch {
	case len(tools) == 0:
		return "plain"
	case len(tools) == 1 && tools[0] == "shell":
		return "review"
	case slices.Contains(tools, "board"):
		return "scoped" + suffix
	default:
		return "tools" + suffix
	}
}

func (c connection) writeTeams(dir string, m MCP, workflow string) ([]string, error) {
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	var names []string
	type variant struct {
		tools []string
		notes bool
	}
	variants := []variant{{}, {tools: m.Tools}}
	if slices.Contains(m.Tools, "board") {
		variants = append(variants, variant{tools: slices.DeleteFunc(slices.Clone(m.Tools), func(name string) bool { return name == "board" })})
	}
	if c.keepsNotes(m.Tools) {
		for _, v := range variants[1:] {
			variants = append(variants, variant{tools: v.tools, notes: true})
		}
	}
	if slices.Contains(m.Tools, "shell") {
		variants = append(variants, variant{tools: []string{"shell"}})
	}
	for _, v := range variants {
		m.Tools = v.tools
		task := Task{profile: c, workflow: workflow, Account: c.account, model: c.Model, MCP: m, notesTeam: v.notes}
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
	return names, nil
}

func Launch(parent context.Context, home, name string, a agent.Actor, m MCP) (*Resident, error) {
	c, err := load(home, name, a)
	if err != nil {
		return nil, err
	}
	if c.online() != nil {
		return nil, errors.New("resident_unsupported")
	}
	dir, err := os.MkdirTemp("", "manager-agent-")
	if err != nil {
		return nil, unavailable
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	server := &Resident{Dir: dir, Binding: c.agentBinding(m.Tools), Done: done, cancel: cancel}
	ready := false
	defer func() {
		if !ready {
			cancel()
			os.RemoveAll(dir)
		}
	}()
	teams := filepath.Join(dir, "teams")
	names, err := c.writeTeams(teams, m, a.Agent.EffectiveWorkflow())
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
	// The engine serves the Actor's own model on its one account, so it
	// gets the reserved folder when that account is a ChatGPT sign-in. The
	// engine keeps its own copy of the open folder and its lock.
	var folder *signin
	if c.provider == "chatgpt" {
		if folder, err = c.openSignin(); err != nil {
			return nil, err
		}
		defer folder.Close()
	}
	cmd := c.engine(ctx, dir, folder, append(args, teams)...)
	cmd.Stderr = &server.stderr
	if cmd.Start() != nil {
		return nil, unavailable
	}
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	// A healthy engine on a busy machine can take seconds to load its
	// teams. The wait ends at once if the engine exits.
	start, stop := context.WithTimeout(ctx, LocalWait)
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
	// A busy machine can delay a healthy answer by seconds. An engine read
	// as unhealthy is restarted, so this errs long.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result struct{ Status string }
	return localJSON(ctx, s.Dir, http.MethodGet, "/health", nil, &result) == nil && result.Status == "ok"
}

func localClient(dir string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// The engine's own headers are small: the bound keeps a broken
			// engine from filling memory. A unix socket connects at once,
			// whatever the load, so a second only catches a missing one.
			DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", filepath.Join(dir, "agent.sock"))
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
