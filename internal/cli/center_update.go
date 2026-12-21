package cli

import (
	"crypto/sha256"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// Capture the original build before a later install replaces its directory
// entry. Never look up a replacement on PATH or in the current repository.
type partnerBuild struct {
	path   string
	digest [sha256.Size]byte
}

func (b partnerBuild) id() string { return fmt.Sprintf("%x", b.digest[:6]) }

func readPartnerBuild(path string) (partnerBuild, error) {
	var empty partnerBuild
	if !filepath.IsAbs(path) {
		return empty, errors.New("cannot determine Manager executable")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0111 == 0 {
		return empty, errors.New("Manager executable missing or unsafe")
	}
	uid := info.Sys().(*syscall.Stat_t).Uid
	if uid != 0 && uid != uint32(os.Geteuid()) {
		return empty, errors.New("unexpected Manager owner")
	}
	f, err := os.Open(path)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return empty, errors.New("Manager changed while checking; retry")
	}
	meta, err := buildinfo.Read(f)
	if err != nil || meta.Path != "manager/cmd/manager" {
		return empty, errors.New("not a Manager build")
	}
	for _, s := range meta.Settings {
		if s.Key == "GOOS" && s.Value != runtime.GOOS || s.Key == "GOARCH" && s.Value != runtime.GOARCH {
			return empty, errors.New("incompatible Manager build")
		}
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return empty, err
	}
	return partnerBuild{path: path, digest: [sha256.Size]byte(hash.Sum(nil))}, nil
}

func (b partnerBuild) verify() error {
	now, err := readPartnerBuild(b.path)
	if err != nil {
		return err
	}
	if now != b {
		return errors.New("installed build changed; retry /update")
	}
	return nil
}

type partnerRestart struct {
	build partnerBuild
	args  []string
}

func (*partnerRestart) Error() string { return "restart Manager" }

func (ch *centerChat) checkUpdate() error {
	d := ch.direct
	if d.queuedUpdate != nil {
		return errors.New("Update already queued · /unqueue to cancel")
	}
	if d.stopping {
		return errors.New("Turn stopping · update cancelled")
	}
	next, err := readPartnerBuild(d.build.path)
	if err != nil {
		return err
	}
	if next == d.build {
		return fmt.Errorf("Already running installed build %s", next.id())
	}
	if ch.pendingTurn() || len(d.commands) > 0 || ch.draft.GetTextLength() != 0 || d.session.Pending() != 0 || d.question != nil {
		// The worker still owns the session. Authorize this exact executable
		// now, but checkpoint only after the turn and all follow-ups commit.
		if len(d.commands) >= maxQueuedCommands {
			return errors.New("Command queue full · /unqueue removes the last command")
		}
		d.queuedUpdate = &next
		d.commands = append(d.commands, "update")
		return nil
	}
	return ch.resumeInstalled(next)
}

func (ch *centerChat) resumeInstalled(next partnerBuild) error {
	d := ch.direct
	if err := ch.restartReady(); err != nil {
		return err
	}
	// Selecting /update is the restart request. Check the same build again
	// before saving and again before starting the replacement UI.
	if err := next.verify(); err != nil {
		return err
	}
	return d.prepareRestart(next)
}

func (ch *centerChat) restartReady() error {
	d := ch.direct
	if ch.pausedIdea != nil {
		return errors.New("Finish Board draft before updating · Board → i")
	}
	if len(d.commands) > 0 {
		return errors.New("finish queued commands before updating")
	}
	if ch.run != nil || len(d.batch.parts) > 0 || ch.draft.GetTextLength() != 0 {
		return errors.New("finish or save your message before updating")
	}
	if board := d.board; board != nil {
		if board.task != nil || board.editor != nil || board.confirm {
			return errors.New("finish the dashboard action before updating")
		}
		for _, chat := range board.chats {
			if chat.run != nil || chat.diff != nil || chat.draft.GetTextLength() != 0 {
				return errors.New("finish Actor work and drafts before updating")
			}
		}
	}
	return nil
}

// Both restart paths must save the layout of the exact session that was
// checkpointed. Only set restart after both writes succeed.
func (d *harnessView) prepareRestart(build partnerBuild) error {
	args, err := d.session.SaveForRestart()
	if err != nil {
		return errors.New("cannot save chat")
	}
	if err = d.session.SavePanel(d.panelLayout()); err != nil {
		return errors.New("cannot save panel layout")
	}
	d.restart = &partnerRestart{build: build, args: args}
	return nil
}
