package direct

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"manager/internal/privatejson"
	"manager/internal/project"
)

// A saved personal terminal, not a script, Actor, private copy or explicitly
// unsaved session. Choose the connection before making any workspace.
func (o options) personalTask(interactive bool) bool {
	return interactive && o.owner == "" && o.task == nil && o.action == "" && o.repo == "" && !o.ephemeral && o.prompt == ""
}

// These are display/launch defaults, not grants. They live outside the
// checkout. No task text, endpoint, credential or directory is a launch option.
type taskLaunch struct {
	ChatOnly bool   `json:"chat_only,omitempty"`
	Protocol string `json:"protocol"`
	Model    string `json:"model"`
	Original string `json:"original,omitempty"` // exact old session, never a pathname
}

func (l *TaskLease) launchName() string { return "start-" + fingerprint(l.id, l.identity) + ".json" }

func (l *TaskLease) readLaunch() (taskLaunch, error) {
	p, err := privatejson.Read[taskLaunch](filepath.Join(l.store.dir, l.launchName()), 4096)
	if err != nil {
		return taskLaunch{}, err
	}
	if *p == (taskLaunch{}) {
		return *p, nil
	}
	switch p.Protocol {
	case "openai-chat", "openai-responses", "anthropic", "chatgpt", claudeProtocol:
	default:
		return taskLaunch{}, errors.New("invalid task connection")
	}
	if !validModelID(p.Model) || p.Original != "" && !sessionID.MatchString(p.Original) {
		return taskLaunch{}, errSpace
	}
	return *p, nil
}

func (p taskLaunch) args(fresh bool) []string {
	if p == (taskLaunch{}) {
		return []string{"--shell"}
	}
	mode := "--shell"
	if p.ChatOnly {
		mode = "--chat-only"
	}
	args := []string{mode, "--provider", p.Protocol, "--model", p.Model}
	if !fresh && p.Original != "" {
		args = append(args, "--resume", p.Original)
	}
	return args
}

func (l *TaskLease) rememberStart(o options, model, original string) error {
	if !validModelID(model) {
		return errors.New("invalid task model")
	}
	launch := taskLaunch{ChatOnly: !o.shell, Protocol: o.protocol, Model: model, Original: original}
	if launch == l.launch {
		return nil
	}
	b, err := json.Marshal(launch)
	if err != nil {
		return err
	}
	if err = writeState(l.store.dir, l.launchName(), b); err != nil {
		return err
	}
	l.launch = launch
	return nil
}

// Track only durable checkpoints. An unused fresh conversation has no saved
// history and must not displace a working resume target. Session files are
// still locked and bound to the exact original account, model and mode.
func (s *session) followTask(o options) {
	s.onCheckpoint = nil
	if l := o.task; l != nil {
		o = options{protocol: o.protocol, shell: o.shell}
		s.onCheckpoint = func(saved *session) error {
			if l.folder {
				return l.linkOriginal(o, saved.saved.Model, saved)
			}
			return l.rememberStart(o, saved.saved.Model, "")
		}
	}
}

// Rebuild the private scope from this root's verified identity. Never use a
// session file to choose a checkout. Only inspect mtimes and opaque IDs, not
// other people's messages. Reject ambiguous prefixes even across tasks.
func (s *TreeStore) findSession(t TaskTree, o options) (string, string, error) {
	var selected, session string
	var newest time.Time
	inspect := func(dir, taskID string) error {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if project.CheckHome(dir) != nil {
			return errSpace
		}
		for _, entry := range entries {
			id := entry.Name()
			if !entry.IsDir() || !sessionID.MatchString(id) || !strings.HasPrefix(id, o.resume) {
				continue
			}
			path := filepath.Join(dir, id)
			if project.CheckHome(path) != nil {
				return errSpace
			}
			st, err := os.Lstat(filepath.Join(path, "session.json"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if !st.Mode().IsRegular() {
				return errSpace
			}
			if session != "" && !o.latest {
				return errors.New("ambiguous session prefix")
			}
			if session == "" || st.ModTime().After(newest) {
				session, selected, newest = id, taskID, st.ModTime()
			}
		}
		return nil
	}
	parent := filepath.Dir(s.dir)
	if err := inspect(filepath.Join(parent, fingerprint(s.source, o.scope(), "")), ""); err != nil {
		return "", "", err
	}
	for id, n := range t.Nodes {
		if n.launch.Original != "" {
			continue
		}
		o.task = &TaskLease{id: id, identity: n.identity}
		cwd := s.Workspace(*n)
		if n.Folder {
			cwd = s.source
		}
		scope := fingerprint(cwd, o.scope(), "")
		if err := inspect(filepath.Join(parent, scope), id); err != nil {
			return "", "", err
		}
	}
	if session == "" {
		return "", "", errNoSavedSession
	}
	return selected, session, nil
}

func (o *options) beginTask(ctx context.Context, s *TreeStore, model string) error {
	t, err := s.Load()
	if err != nil {
		return err
	}
	var id string
	if o.latest || o.resume != "" {
		id, o.resume, err = s.findSession(t, *o)
		if err != nil {
			return err
		}
		o.latest = false
		// Original folder histories keep their exact access, scope and location.
		if id == "" {
			return nil
		}
	} else {
		label := "Untitled · " + rand.Text()[:5]
		if len(t.Nodes) >= 4096 || t.bytes+len(label) > boardLimit {
			return errTreeLimit
		}
		_, e := os.Lstat(filepath.Join(s.source, ".git"))
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		id, err = s.NewRoot(ctx, label, !o.shell || os.IsNotExist(e))
		if err != nil {
			return err
		}
		t, err = s.Load()
		if err != nil {
			return err
		}
	}
	if t.Node(id).ID == "" {
		return errTreeChanged
	}
	l, err := s.Work(id, t.Stamp(id))
	if err != nil {
		return err
	}
	if o.resume == "" {
		if err = l.rememberStart(*o, model, ""); err != nil {
			l.Close()
			return err
		}
	}
	o.task = l
	return nil
}

// An older history already has a verified folder and session lock. Give
// that work a private Markdown home; do not copy the history or interpret a
// path in project files. Remember its task on clear/fork or model changes.
func (s *TreeStore) originalTask(ctx context.Context, o options, model string, session *session) (*TaskLease, error) {
	link, err := session.originalLink()
	if err != nil {
		return nil, err
	}
	id := *link
	if id == "" {
		label := "Original folder · " + session.id[:8]
		id, err = s.NewRoot(ctx, label, true)
		if err != nil {
			return nil, err
		}
	} else if !spaceKey.MatchString(id) {
		return nil, errSpace
	}
	tree, err := s.Load()
	if err != nil {
		return nil, err
	}
	if tree.Node(id).ID == "" || (*link != "" && !tree.Node(id).Folder) {
		return nil, errTreeChanged
	}
	l, err := s.Work(id, tree.Stamp(id))
	if err != nil {
		return nil, err
	}
	l.folder, l.atSource = true, true
	if err = l.linkOriginal(o, model, session); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (s *session) originalLink() (*string, error) {
	return privatejson.Read[string](filepath.Join(s.dir, "original-task.json"), 128)
}

func (l *TaskLease) linkOriginal(o options, model string, s *session) error {
	if !l.folder {
		return errSpace
	}
	if (taskLaunch{ChatOnly: !o.shell, Protocol: o.protocol, Model: model, Original: s.id}) == l.launch {
		return nil
	}
	link, err := s.originalLink()
	if err != nil {
		return err
	}
	if *link != "" && *link != l.id {
		return errTreeChanged
	}
	if *link == "" {
		data, _ := json.Marshal(l.id)
		if err := writeState(s.dir, "original-task.json", data); err != nil {
			return err
		}
	}
	return l.rememberStart(o, model, s.id)
}

// Switching old folder histories is safe only within the same verified
// directory, provider and access scope. Never assign a history to whichever
// task happened to be visible. Acquire its own lease before releasing ours.
func (c *conversation) switchOriginal(next *session) error {
	o := c.launch
	l := o.task
	link, err := next.originalLink()
	if err != nil {
		return err
	}
	if *link == l.id {
		return l.linkOriginal(o, c.modelID, next)
	}
	target, err := l.store.originalTask(context.Background(), o, c.modelID, next)
	if err != nil {
		return err
	}
	if err = l.finishWork(c.undo); err != nil {
		target.Close()
		return err
	}
	target.standalone = l.standalone
	target.ShowWorker(c.modelID, l.window)
	l.Close()
	// The terminal and its deferred cleanup both own this handle. Retarget
	// the handle between turns, never the ID of an existing lock.
	*l = *target
	return nil
}

// Enter once, before opening the history, project instructions, Bash, tabs
// or undo. Return to the launch folder for navigation and verified updates.
func (l *TaskLease) enter() (func() error, error) {
	if _, err := l.current(); err != nil {
		return nil, err
	}
	prev, err := os.Open(".")
	if err != nil {
		return nil, err
	}
	if err = os.Chdir(l.workspace()); err != nil {
		prev.Close()
		return nil, err
	}
	return func() error { return errors.Join(prev.Chdir(), prev.Close()) }, nil
}

func (chat *Chat) TaskLocation(window string) (*TreeStore, string) {
	if chat.c == nil || chat.c.launch.task == nil {
		return nil, ""
	}
	l := chat.c.launch.task
	l.ShowWorker(chat.Model, window)
	return l.store, l.id
}

// Board pins refer to the launch folder, not the new checkout.
func (chat *Chat) LaunchFolder() string {
	if chat != nil && chat.c != nil && chat.c.launch.task != nil && chat.c.launch.task.store != nil {
		return chat.c.launch.task.store.source
	}
	return ""
}
func (chat *Chat) OriginalFolder() bool {
	return chat != nil && chat.c != nil && chat.c.launch.task != nil && chat.c.launch.task.folder
}

func newTaskPrompt() bool {
	fmt.Fprint(os.Stdout, "New private task · Bash uses committed Git HEAD or a blank workspace outside Git.\n")
	return (&preferences{}).chooseShell(os.Stdin, os.Stdout, "new task workspace", "", "", "")
}
