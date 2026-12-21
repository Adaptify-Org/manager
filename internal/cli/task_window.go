package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"manager/internal/direct"
)

// A durable Manager window can hold several independent task terminals. A
// task terminal is addressed only inside that window; don't take over a
// different client or infer the task from a tmux title or checkout name.
type taskWindow struct {
	home, dir, session, pane, back string
}

var taskPaneID = regexp.MustCompile(`^%[0-9]+$`)

func currentTaskWindow() taskWindow {
	home, dir, prefix, err := windowScope()
	pane := os.Getenv("TMUX_PANE")
	if err != nil || !taskPaneID.MatchString(pane) || !strings.HasPrefix(os.Getenv("TMUX"), filepath.Join(home, workSocket)+",") {
		return taskWindow{}
	}
	win := taskWindow{home: home, dir: dir, pane: pane}
	name, err := win.sessionOf(pane)
	kind, id, ok := strings.Cut(strings.TrimPrefix(name, prefix), "-")
	if err != nil || !strings.HasPrefix(name, prefix) || !ok || kind != "chat" && kind != "tasks" || len(id) != 12 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return taskWindow{}
	}
	win.session = name
	return win
}

func (w taskWindow) sessionOf(pane string) (string, error) {
	if !taskPaneID.MatchString(pane) {
		return "", errors.New("invalid task pane")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd, err := privateMux(ctx, w.home, workSocket, "display-message", "-p", "-t", pane, "#{session_name}")
	if err != nil {
		return "", err
	}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
func (w taskWindow) id() string {
	if w.session == "" {
		return ""
	}
	return w.session[len(w.session)-12:]
}
func (w taskWindow) address() string {
	if w.session == "" {
		return ""
	}
	return w.id() + w.pane
}
func (w taskWindow) focus(pane string) error {
	if s, err := w.sessionOf(pane); err != nil || s == "" || s != w.session {
		return errors.New("window changed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd, err := privateMux(ctx, w.home, workSocket, "select-window", "-t", pane)
	if err != nil {
		return err
	}
	return cmd.Run()
}
func (w taskWindow) owns(worker direct.TaskWorker) bool {
	window, pane, ok := strings.Cut(worker.Window, "%")
	return ok && w.session != "" && window == w.id() && taskPaneID.MatchString("%"+pane)
}
func (w taskWindow) follow(store *direct.TreeStore, t direct.TaskTree, id string) bool {
	owner := store.Workers(t)[t.Node(id).Root()]
	if owner.ID != id || !w.owns(owner) {
		return false
	}
	_, pane, _ := strings.Cut(owner.Window, "%")
	return w.focus("%"+pane) == nil
}
