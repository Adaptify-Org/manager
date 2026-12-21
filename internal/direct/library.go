// Satisfies: S2.7.6.
package direct

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"manager/internal/harness"
	"manager/internal/privatejson"
	"manager/internal/project"
)

// SessionInfo is the local picker row, not a provider credential or permission.
type SessionInfo struct {
	ID, Model, Title string
	Updated          time.Time
	Exchanges        int
}

func (r SessionInfo) String() string {
	return fmt.Sprintf("%s  %s  %s  %d turns  %s", r.ID, r.Updated.Format("Jan 02 15:04"), display(r.Model), r.Exchanges, display(r.Title))
}

func (o options) scope() string {
	scope := o.repo
	if o.shell {
		scope = "local-shell"
	}
	if o.protocol != "openai-chat" && o.protocol != "" {
		scope = o.protocol + ":" + scope
	}
	if o.task != nil && !o.task.folder {
		scope = "task:" + o.task.id + ":" + o.task.identity + ":" + scope
	}
	if o.owner != "" {
		scope = "actor:" + o.owner + ":" + scope
	}
	return scope
}

// Import only a closed live session from the same directory, protocol,
// provider, key and model. Fork its replay, not its approvals or usage ledger.
func (c *conversation) adoptSession(o options, base, key, model string) error {
	if o.owner == "" || !o.shell || !sessionID.MatchString(o.adopt) {
		return errors.New("expected full private live session ID")
	}
	o.owner = ""
	source, err := openSession(o.scope(), o.branch, o.adopt, false)
	if err != nil {
		return err
	}
	defer source.close()
	if source.saved.Engine == nil {
		return errors.New("only live GoHand or Claude chats can be adopted")
	}
	if err := source.bind(c.Harness, base, key, model); err != nil {
		return err
	}
	copied := *source.saved.Engine
	if err := copied.ResetRoutingID(); err != nil {
		return err
	}
	c.session.saved.Engine = &copied
	return nil
}

// Pin one terminal to one Actor and one saved session. A new provider or
// history must go through admission, not silently lose the Actor binding.
func (chat *Chat) Owned() bool { return chat.c != nil && chat.c.launch.owner != "" }

var errActorPinned = errors.New("Actor session pinned · quit and relaunch with manager actor")

// Checkpoint after exclusive admission, including before the first turn.
func (chat *Chat) CheckpointActor() error {
	if !chat.Owned() || chat.c.session == nil || !chat.CanInspectTeam() && !chat.BoardOnly() {
		return errActorPinned
	}
	return chat.c.session.save(chat.c.Harness)
}

func sessionRows(root string) ([]SessionInfo, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var rows []SessionInfo
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !sessionID.MatchString(id) {
			continue
		}
		dir := filepath.Join(root, id)
		if err := project.CheckHome(dir); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, "session.json")
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		r, err := privatejson.Read[savedSession](path, sessionLimit)
		if err != nil || r.ID != id {
			return nil, errors.New("invalid or unsafe harness session")
		}
		row := SessionInfo{ID: id, Model: r.Model, Updated: info.ModTime(), Exchanges: len(r.Transcript.History)}
		if row.Exchanges > 0 {
			title := []rune(strings.Join(strings.Fields(r.Transcript.History[0].Prompt), " "))
			row.Title = string(title[:min(72, len(title))])
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
	return rows, nil
}

func (o options) library(args []string, out io.Writer) error {
	if o.action == "sessions" && len(args) == 0 {
		root, err := stateDir(o.scope(), o.branch)
		if err != nil {
			return err
		}
		rows, err := sessionRows(root)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			fmt.Fprintln(out, "No sessions in this mode. Use --shell for live sessions or the original workspace flags.")
		}
		for _, row := range rows {
			fmt.Fprintln(out, row.String())
		}
		return nil
	}
	if len(args) != 1 || args[0] == "" {
		return errors.New("use sessions, export ID, trace ID or delete --yes FULL_ID")
	}
	if o.action == "delete" && (!o.yes || !sessionID.MatchString(args[0])) {
		return errors.New("delete requires --yes and a full ID; this also removes any private checkout and traces")
	}
	s, err := openSession(o.scope(), o.branch, args[0], false)
	if err != nil {
		return err
	}
	defer s.lock.Close()
	switch o.action {
	case "export":
		// Export only canonical exchanges, never the state binding or host metadata.
		return json.NewEncoder(out).Encode(struct {
			ID, Model string
			History   harness.Context
		}{s.id, s.saved.Model, s.saved.Transcript.History})
	case "delete":
		if err := os.RemoveAll(s.dir); err != nil {
			return err
		}
		fmt.Fprintln(out, "Deleted session", s.id)
		return nil
	case "trace":
		return printTrace(s.dir, out)
	}
	return errors.New("unknown session operation")
}

func (chat *Chat) Sessions() ([]SessionInfo, error) {
	if chat.c == nil || chat.c.session == nil {
		return nil, errors.New("ephemeral chat has no saved sessions")
	}
	return sessionRows(filepath.Dir(chat.c.session.dir))
}

type sessionAction int

const (
	resumeSession sessionAction = iota
	forkSession
	freshSession
)

// Clear starts a new conversation on the same connection. Never overwrite
// the previous transcript or reuse its provider-side conversation state.
func (chat *Chat) Clear() error {
	if chat.Owned() {
		return errActorPinned
	}
	c := chat.c
	if c == nil || c.switchTo == nil {
		return errors.New("no open chat")
	}
	if c.launch.repo != "" {
		return errors.New("private Git copy: start a new session instead")
	}
	if chat.Pending() != 0 {
		return errors.New("finish queued messages before clearing")
	}
	if c.session != nil {
		// Retry checkpointing before switching if the last turn failed to save.
		if len(c.Context) > len(c.session.saved.Transcript.History) || c.session.saveFailed {
			if err := c.session.save(c.Harness); err != nil {
				return fmt.Errorf("cannot save current chat: %w", err)
			}
		}
		if err := c.switchTo("", freshSession); err != nil {
			return err
		}
		chat.ID = c.session.id
	} else {
		if err := c.Resume(harness.Transcript{}); err != nil {
			return err
		}
		c.classicRouteID = ""
		if c.engine != nil {
			c.engine.state = new(engineState)
			if c.live {
				c.engine.state.Instructions = projectInstructions(c.cwd) + skillCatalog(c.skills)
			}
		}
		if c.undo != nil {
			c.undo = &undoLog{}
		}
	}
	c.actorStatus, c.messaging, c.pane, c.paneWrite = nil, nil, nil, false
	return nil
}

// Open a fresh locked session before releasing the old one. A fork shares
// neither the mutable history nor an authorization fingerprint with its parent.
func (c *conversation) switchSession(id string, fork bool) error {
	if c.session == nil || c.switchTo == nil {
		return errors.New("not a saved session")
	}
	if !fork && id == c.session.id {
		return nil
	}
	if fork {
		return c.switchTo(id, forkSession)
	}
	return c.switchTo(id, resumeSession)
}

func (chat *Chat) Switch(id string, fork bool) error {
	if chat.Owned() {
		return errActorPinned
	}
	if chat.c == nil {
		return errors.New("no open chat")
	}
	if err := chat.c.switchSession(id, fork); err != nil {
		return err
	}
	chat.c.actorStatus = nil
	chat.c.messaging = nil
	chat.ID = chat.c.session.id
	return nil
}

func (c *conversation) configureSwitch(o options, base, key string) {
	c.launch, c.bindingBase = o, base
	c.switchTo = func(target string, action sessionAction) error {
		fork := action == forkSession
		if o.repo != "" {
			return errors.New("private workspace: reopen with --resume ID and the same workspace flags")
		}
		if action == resumeSession && !sessionID.MatchString(target) {
			return errors.New("select a full session ID")
		}
		if fork && len(c.Context) == 0 {
			return errors.New("nothing to fork yet")
		}
		if action != resumeSession {
			target = ""
		}
		next, err := openSession(o.scope(), o.branch, target, false)
		if err != nil {
			return err
		}
		ok := false
		defer func() {
			if !ok {
				next.close()
			}
		}()
		var state harness.Harness
		if err := next.bind(&state, base, key, c.modelID); err != nil {
			return err
		}
		next.followTask(o)
		if action == freshSession && c.engine != nil {
			next.saved.Engine = new(engineState)
		}
		if fork {
			if err := state.Resume(c.Transcript()); err != nil {
				return err
			}
			if c.engine != nil {
				copied := *c.engine.state
				if err := copied.ResetRoutingID(); err != nil {
					return err
				}
				next.saved.Engine = &copied
			}
			if err := next.save(&state); err != nil {
				return err
			}
		}
		if (next.saved.Engine == nil) != (c.engine == nil) {
			return errors.New("different runtime; reopen with --resume ID")
		}
		if action == resumeSession && o.task != nil && o.task.folder {
			if err := c.switchOriginal(next); err != nil {
				return err
			}
		}
		if err := c.Resume(state.Transcript()); err != nil {
			return err
		}
		if c.engine != nil {
			if c.live && (next.saved.Engine.Items == "" || next.saved.Engine.Imported) {
				next.saved.Engine.Instructions = projectInstructions(c.cwd) + skillCatalog(c.skills)
			}
			c.engine.state = next.saved.Engine
		}
		old := c.session
		c.session = next
		ok = true
		old.close()
		if c.undo != nil {
			c.undo = &undoLog{}
		}
		return nil
	}
}
