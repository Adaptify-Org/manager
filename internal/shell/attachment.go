package shell

import (
	"context"
	"os"
	"strings"
	"syscall"

	"manager/internal/volume"
)

// Attachment is a private ceiling on a second checkout. Every use requires
// an operator decision. A command never receives the operator's host path.
// Satisfies: S1.19.3.
type Attachment struct {
	Root   string `yaml:"root"`
	Branch string `yaml:"branch"`
	Mode   string `yaml:"mode,omitempty"`
}

func (a Attachment) checkout(t Terminal) Terminal {
	return Terminal{Workspace: t.Workspace, Root: a.Root, Branch: a.Branch}
}

func (a Attachment) Valid(t Terminal) bool {
	return t.Root != "" && a.Root != "" && (a.Mode == "" || a.Mode == "ro" || a.Mode == "rw") &&
		!strings.HasPrefix(t.Root+"/", a.Root+"/") && !strings.HasPrefix(a.Root+"/", t.Root+"/") &&
		a.checkout(t).Valid()
}

func checkoutArgs(root, target string, readOnly bool) []string {
	source := "type=bind,source=" + root + ",target=" + target + ",bind-recursive=disabled"
	if readOnly {
		source += ",readonly"
	}
	return []string{"--mount", source, "--mount", "type=bind,source=" + root + "/.git,target=" + target + "/.git,readonly,bind-recursive=disabled"}
}

// Reuse a parent lock only while its session is exclusively held. Recheck
// the active branch and directory identity even when borrowing the lock.
func lockCheckout(t Terminal, parent *os.File) (*os.File, error) {
	f := parent
	if f == nil {
		var err error
		f, err = os.Open(t.Root)
		if err != nil {
			return nil, unavailable
		}
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			f.Close()
			return nil, busyWorkspace
		}
	}
	held, err := f.Stat()
	current, statErr := os.Stat(t.Root)
	if err != nil || statErr != nil || !os.SameFile(held, current) || !t.Valid() {
		if parent == nil {
			f.Close()
		}
		return nil, unavailable
	}
	if parent != nil {
		return nil, nil
	}
	return f, nil
}

// RunMounted gives exactly one command a second checkout. No extra files,
// background jobs or network sockets enter the long-lived container.
func (s *Session) RunMounted(ctx context.Context, c Config, alias string, a Attachment, script string, call Call) (string, error) {
	if !s.mu.TryLock() {
		return "", busyWorkspace
	}
	defer s.mu.Unlock()
	if s.closed || !volume.ValidName(alias) || !a.Valid(c.Terminal) || s.owner != nil && !c.Equal(s.config) {
		return "", unavailable
	}
	child := NewSession(s.unlimited)
	defer child.Close()
	child.parentCheckout, child.alias, child.extra, child.groups = s.checkout, alias, a, s.groups
	c.Persist, c.Terminal.Network = false, false
	return child.Call(ctx, c, script, call)
}
