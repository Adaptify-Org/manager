// Satisfies: S2.7.6.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"manager/internal/privatejson"
	"manager/internal/project"
)

// The file can enable watching only the exact launcher already in use.
// Never take an exec target, arguments, or URL from configuration.
type autoUpdateConfig struct {
	Enabled  bool   `json:"enabled"`
	Launcher string `json:"launcher"`
}

func autoUpdateHome() (string, error) {
	home := os.Getenv("MANAGER_HOME")
	if home == "" {
		base, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(base, ".manager")
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("MANAGER_HOME must be absolute")
	}
	return home, nil
}

func readAutoUpdate(home string) (autoUpdateConfig, error) {
	if err := project.CheckHome(home); err != nil {
		if os.IsNotExist(err) {
			return autoUpdateConfig{}, nil
		}
		return autoUpdateConfig{}, err
	}
	cfg, err := privatejson.Read[autoUpdateConfig](filepath.Join(home, "auto-update.json"), 4096)
	if err != nil {
		return autoUpdateConfig{}, err
	}
	return *cfg, nil
}

func trustedLauncher(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() {
			return false
		}
		uid := st.Sys().(*syscall.Stat_t).Uid
		if uid != 0 && uid != uint32(os.Geteuid()) || st.Mode().Perm()&0022 != 0 && !(uid == 0 && st.Mode()&os.ModeSticky != 0) {
			return false
		}
		if filepath.Dir(dir) == dir {
			return true
		}
	}
}

func setAutoUpdate(home, path string, on bool) error {
	if on && !trustedLauncher(path) {
		return errors.New("auto-update needs a trusted Manager installation directory")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	if _, err := readAutoUpdate(home); err != nil {
		return err
	}
	if !on {
		path = ""
	}
	data, err := json.Marshal(autoUpdateConfig{on, path})
	if err != nil || len(data) >= 4096 {
		return errors.New("invalid launcher path")
	}
	f, err := os.CreateTemp(home, ".auto-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(home, "auto-update.json"))
}

func autoUpdateCommand(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "status" && args[0] != "on" && args[0] != "off" {
		return errors.New("use manager auto-update on|off|status")
	}
	home, err := autoUpdateHome()
	if err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] != "status" {
		if args[0] == "on" {
			if _, err := readPartnerBuild(path); err != nil {
				return err
			}
		}
		if err := setAutoUpdate(home, path, args[0] == "on"); err != nil {
			return err
		}
	}
	cfg, err := readAutoUpdate(home)
	if err != nil {
		return err
	}
	if !cfg.Enabled {
		fmt.Println("Auto-update off")
		return nil
	}
	fmt.Printf("Auto-update on · %s\nIdle partner terminals resume the same chat and access mode after a local installation. No downloads.\n", cfg.Launcher)
	if cfg.Launcher != path {
		fmt.Println("This executable is not the selected installation.")
	}
	return nil
}

type autoUpdater struct {
	checked    os.FileInfo
	pending    *partnerBuild
	quietSince time.Time
	state      string
}

// Called by the terminal event loop, not the session worker. Probe only
// metadata on steady-state ticks. Never resume from a different launcher.
func (a *terminalApp) autoUpdate(now time.Time) bool {
	// Only an explicit /update can hand off live terminals.
	if a.partner == nil || len(a.dock.tabs) > 0 {
		return false
	}
	ch := a.partner.chat
	d := ch.direct
	u := &d.auto
	home, err := autoUpdateHome()
	if err != nil || d.build.path == "" {
		return false
	}
	cfg, err := readAutoUpdate(home)
	if err != nil || !cfg.Enabled || cfg.Launcher != d.build.path {
		u.pending = nil
		u.checked = nil
		u.state = "off"
		return false
	}
	u.state = "on"
	if d.outline != nil && d.outline.focus || a.active != a.partner || a.native || a.discardPaste || a.mouse.down || a.partner.pasting || ch.pendingTurn() || ch.menu != nil || ch.inspect != nil || !ch.editing || !d.follow || ch.draft.GetTextLength() != 0 || ch.failure != "" || ch.pausedIdea != nil {
		u.quietSince = now
		return false
	}
	if now.Sub(u.quietSince) < 10*time.Second {
		return false
	}
	info, err := os.Lstat(d.build.path)
	if err != nil || !info.Mode().IsRegular() || !trustedLauncher(d.build.path) {
		u.state = "paused · check installation"
		return false
	}
	if u.checked == nil || !os.SameFile(u.checked, info) || u.checked.Size() != info.Size() || !u.checked.ModTime().Equal(info.ModTime()) {
		next, err := readPartnerBuild(d.build.path)
		if err != nil {
			u.state = "paused · check installation"
			return false
		}
		u.checked = info
		u.pending = nil
		if next != d.build {
			u.pending = &next
			u.quietSince = now
			u.state = "update ready"
			return false
		}
	}
	if u.pending == nil {
		return false
	}
	if ch.restartReady() != nil || d.link != nil || d.team != nil || d.question != nil || d.board != nil && (len(d.board.chats) > 0 || d.board.chat != nil) || !d.session.AutoRestartReady() {
		u.state = "deferred · use /update"
		return false
	}
	if u.pending.verify() != nil {
		u.checked = nil
		return false
	}
	current, err := readAutoUpdate(home)
	if err != nil || current != cfg {
		return false
	}
	if err := d.prepareRestart(*u.pending); err != nil {
		u.state = "paused · " + err.Error()
		return false
	}
	return true
}
