// The previous UI waits for its replacement after R. Further reloads return
// to the same waiter, so neither processes nor session locks accumulate.
// Satisfies: S2.7.3.
package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"

	"manager/internal/driver"
	"manager/runtime"
)

const maxReload = 8 << 20

var errReload = errors.New("chat target changed")

type reloadChat struct {
	Team, Actor, Profile string
	Revision             uint64
	Address              runtime.InboxAddress
	Work, Active         bool
	Model                driver.ModelChoice
	Draft                string
	Turns                []chatTurn
	Scroll               int
	Replay               *runtime.ChatReplay
}

func (c *center) handoff() ([]byte, error) {
	var chats []reloadChat
	for _, ch := range c.chats {
		if ch.mustChoose {
			return nil, errors.New("select an available model first")
		}
		if ch.run != nil || ch.diff != nil || ch.reset || ch.menu != nil || ch.inspect != nil {
			return nil, errors.New("finish current action")
		}
		r, err := runtime.ReadStatus(ch.team.Dir)
		if err != nil || r.Revision != ch.revision || ch.profile == "" || driver.ResidentBinding(ch.team.Dir, ch.key.actor, r.Actors[ch.key.actor]) != ch.profile {
			return nil, errReload
		}
		record := reloadChat{
			Team: ch.team.ID, Actor: ch.key.actor, Profile: ch.profile, Revision: ch.revision,
			Address: ch.key.address, Work: ch.key.work, Active: ch == c.chat, Model: ch.model,
			Draft: ch.draft.GetText(), Turns: ch.turns, Scroll: ch.scroll,
		}
		if ch.release != nil && len(ch.turns) > 0 {
			p := ch.session.Replay()
			record.Replay = &p
		}
		chats = append(chats, record)
	}
	data, err := json.Marshal(chats)
	if err != nil || len(data) > maxReload {
		return nil, errors.New("chat buffer too large")
	}
	return data, nil
}

// Rebuild links from the local registry, not paths or grants in the message.
func (c *center) restoreChats(data []byte) error {
	var saved []reloadChat
	if len(data) > maxReload || json.Unmarshal(data, &saved) != nil {
		return errReload
	}
	c.refresh()
	actors := c.rows
	c.chats = make(map[chatKey]*centerChat)
	for _, rec := range saved {
		idx := slices.IndexFunc(actors, func(r centerRow) bool {
			return r.team.ID == rec.Team && r.title == rec.Actor && r.revision == rec.Revision
		})
		if idx < 0 || len(rec.Turns) > 16 || len(rec.Draft) > chatLimit || rec.Scroll < 0 {
			return errReload
		}
		row := actors[idx]
		target := &center{options: c.options, rows: actors, cursor: idx, chats: c.chats}
		if rec.Work {
			if target.workBoard(row.team, rec.Actor, rec.Address.Project) != nil || target.address != rec.Address {
				return errReload
			}
		} else {
			if rec.Address != (runtime.InboxAddress{}) {
				if target.connect(row.team, rec.Actor, rec.Address.Project, string(rec.Address.WorkspaceID)) != nil {
					return errReload
				}
			} else if !row.canRun {
				return errReload
			}
			target.openChat()
		}
		ch := target.chat
		if ch == nil || ch.profile == "" || ch.profile != rec.Profile || !slices.Contains(ch.models, rec.Model) {
			return errReload
		}
		if rec.Replay != nil {
			ch.sessionID = rec.Replay.ID
			if !sessionID.MatchString(ch.sessionID) {
				return errReload
			}
			if rec.Work {
				if ch.beginWork(ch.sessionID) != nil {
					return errReload
				}
				release, err := markSession(ch.team.Dir, ch.key.actor, ch.sessionID)
				if err != nil {
					return errReload
				}
				ch.release = release
			} else if ch.startSession() != nil {
				return errReload
			}
			if ch.session.RestoreReplay(*rec.Replay, rec.Address) != nil {
				return errReload
			}
		} else if len(rec.Turns) > 0 {
			return errReload
		}
		ch.model, ch.turns, ch.scroll, ch.editing = rec.Model, rec.Turns, rec.Scroll, false
		ch.mustChoose = false
		ch.draft.SetText(rec.Draft, true)
		if rec.Active {
			*c = *target
		}
	}
	if c.chat == nil || len(c.chats) != len(saved) {
		return errReload
	}
	return nil
}

// Pass the transcript only over a private socket. Both UIs keep the real
// terminal on stdin/stdout. The child closes the descriptor on every exec.
func (o options) center() error {
	path, err := os.Executable()
	if err != nil {
		return err
	}
	var state []byte
	if err = o.centerScreen(nil, nil, &state); err != nil {
		return err
	}
	for len(state) > 0 {
		next, started, err := replaceCenter(path, state)
		if err != nil && !started {
			// An incompatible or missing build must not eat the conversation.
			next = nil
			if err = o.centerScreen(state, nil, &next); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		state = next
	}
	return nil
}

func replaceCenter(path string, state []byte) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return nil, false, errReload
	}
	uid := info.Sys().(*syscall.Stat_t).Uid
	if uid != 0 && uid != uint32(os.Geteuid()) {
		return nil, false, errReload
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, false, err
	}
	unix.CloseOnExec(pair[0])
	unix.CloseOnExec(pair[1])
	parent := os.NewFile(uintptr(pair[0]), "reload")
	defer parent.Close()
	child := os.NewFile(uintptr(pair[1]), "center")
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"tui"}
	}
	cmd := exec.Command(path, append([]string{"__center_reload"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{child}
	err = cmd.Start()
	child.Close()
	if err != nil {
		return nil, false, err
	}
	_, err = parent.Write(state)
	unix.Shutdown(pair[0], unix.SHUT_WR)
	var ack [1]byte
	if err == nil {
		_, err = io.ReadFull(parent, ack[:])
	}
	if err != nil || ack[0] != 1 {
		parent.Close()
		cmd.Wait()
		return nil, false, errReload
	}
	next, err := io.ReadAll(io.LimitReader(parent, maxReload+1))
	parent.Close()
	if wait := cmd.Wait(); wait != nil {
		return nil, true, wait
	}
	if len(next) > maxReload {
		return nil, true, errReload
	}
	return next, true, err
}

func reloadedCenter(args []string) error {
	unix.CloseOnExec(3)
	socket := os.NewFile(3, "center")
	defer socket.Close()
	o, err := parse(args)
	if err != nil || o.action != "center" {
		return errReload
	}
	data, err := io.ReadAll(io.LimitReader(socket, maxReload+1))
	if err != nil || len(data) == 0 || len(data) > maxReload {
		return errReload
	}
	var next []byte
	ready := func() error { _, err := socket.Write([]byte{1}); return err }
	if err := o.centerScreen(data, ready, &next); err != nil {
		return err
	}
	if len(next) > 0 {
		_, err = socket.Write(next)
	}
	return err
}
