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
	return scope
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

// Open a fresh locked session before releasing the old one. A fork shares
// neither the mutable history nor an authorization fingerprint with its parent.
func (c *conversation) switchSession(id string, fork bool) error {
	if c.session == nil || c.switchTo == nil {
		return errors.New("not a saved session")
	}
	if !fork && id == c.session.id {
		return nil
	}
	return c.switchTo(id, fork)
}

func (chat *Chat) Switch(id string, fork bool) error {
	if chat.c == nil {
		return errors.New("no open chat")
	}
	if err := chat.c.switchSession(id, fork); err != nil {
		return err
	}
	chat.c.actorStatus = nil
	chat.ID = chat.c.session.id
	return nil
}

func (c *conversation) configureSwitch(o options, base, key string) {
	c.switchModel = func(id string) error { return c.startModel(o, base, id) }
	c.switchTo = func(target string, fork bool) error {
		if o.repo != "" {
			return errors.New("private workspace: reopen with --resume ID and the same workspace flags")
		}
		if !fork && !sessionID.MatchString(target) {
			return errors.New("select a full session ID")
		}
		if fork && len(c.Context) == 0 {
			return errors.New("nothing to fork yet")
		}
		if fork {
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
		if fork {
			if err := state.Resume(c.Transcript()); err != nil {
				return err
			}
			if c.engine != nil {
				copied := *c.engine.state
				next.saved.Engine = &copied
			}
			if err := next.save(&state); err != nil {
				return err
			}
		}
		if (next.saved.Engine == nil) != (c.engine == nil) {
			return errors.New("different runtime; reopen with --resume ID")
		}
		if err := c.Resume(state.Transcript()); err != nil {
			return err
		}
		if c.engine != nil {
			if c.live && next.saved.Engine.Items == "" {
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
