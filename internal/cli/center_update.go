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

	"manager/internal/direct"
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

func runPartner(args []string) error {
	err := direct.RunUI(args, harnessScreen)
	var restart *partnerRestart
	if !errors.As(err, &restart) {
		return err
	}
	// RunUI has restored the terminal and released the session lock. Do not
	// spawn a second writer, leave a waiting process or replay a prompt.
	if err := restart.build.verify(); err != nil {
		return err
	}
	path := restart.build.path
	return syscall.Exec(path, append([]string{path}, restart.args...), os.Environ())
}

func (ch *centerChat) checkUpdate(editing bool) error {
	d := ch.direct
	next, err := readPartnerBuild(d.build.path)
	if err != nil {
		return err
	}
	if next == d.build {
		return fmt.Errorf("Already running installed build %s", next.id())
	}
	if err := ch.restartReady(); err != nil {
		return err
	}
	if _, err := d.session.RestartArgs(); err != nil {
		return err
	}
	d.inspection = fmt.Sprintf("Running:   %s\nInstalled: %s\n\nRestart with the installed build and resume this chat?\n%s · %s\n\nUndo history, temporary team access and dashboard chats will close. No download or installation.", d.build.id(), next.id(), d.session.Model, d.session.Mode)
	if d.session.Mode == "Live Bash" {
		d.inspection += "\nConfirm to allow live Bash again for this chat."
	}
	ch.inspect = &signatureView{page: "context", wasEditing: editing, update: &next}
	ch.editing = false
	return nil
}

func (ch *centerChat) restartReady() error {
	d := ch.direct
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

func (ch *centerChat) confirmUpdate() bool {
	v := ch.inspect
	if err := ch.restartReady(); err != nil {
		v.notice = err.Error()
		return false
	}
	if err := v.update.verify(); err != nil {
		v.notice = err.Error()
		return false
	}
	args, err := ch.direct.session.SaveForRestart()
	if err != nil {
		v.notice = "Cannot save chat · update cancelled"
		return false
	}
	ch.direct.restart = &partnerRestart{build: *v.update, args: args}
	return true
}
