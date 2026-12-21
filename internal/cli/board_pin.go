package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"manager/internal/privatejson"
	"manager/internal/project"
)

// A directory preference for the human's Board, never an Actor binding,
// provider tool, or authority to publish. Only the shared address is pinnable.
// Store neither a path from the checkout nor any chat or Board content.
type boardPin struct {
	Team, Actor, Project    string
	Revision, Device, Inode uint64
}

func pinPath() (string, error) { return pinPathAt("") }
func pinPathAt(dirName string) (string, error) {
	home, err := managerHome()
	if err != nil {
		return "", err
	}
	if err := project.CheckHome(home); err != nil {
		return "", err
	}
	// Same canonical launch-directory identity as a directory registration.
	dir, err := project.Resolve(home, filepath.Join(dirName, "compose.yaml"), "")
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "board-home-"+dir.ID+".json"), nil
}

func pinFor(t *partnerTeam, reader, name string) boardPin {
	info := t.dirInfo.Sys().(*syscall.Stat_t)
	return boardPin{t.ID, reader, name, t.revision, uint64(info.Dev), uint64(info.Ino)}
}

func (pin boardPin) open() (*center, error) {
	team, err := selectPartnerTeam(pin.Team)
	if err != nil || team.Kind() != "named" || pin != pinFor(team, pin.Actor, pin.Project) {
		return nil, errTeamUnavailable
	}
	b := &center{}
	if err = b.connect(team.Project, pin.Actor, pin.Project, "shared"); err != nil {
		return nil, err
	}
	if b.client.revision != pin.Revision {
		return nil, errTeamUnavailable
	}
	return b, nil
}

func (o options) pinBoard() error {
	path, err := pinPath()
	if err != nil {
		return err
	}
	if len(o.args) == 1 && o.args[0] == "unpin" {
		if o.name != "" || o.legacy {
			return errors.New("use manager board unpin in the launch directory")
		}
		if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		if o.json {
			return output(map[string]bool{"pinned": false})
		}
		fmt.Println("Directory Board unpinned · shared work unchanged")
		return nil
	}
	if o.name == "" || o.args[2] != "shared" {
		return errors.New("use manager -p TEAM board ACTOR PROJECT shared pin")
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	team, err := selectPartnerTeam(p.ID)
	if err != nil || team.ID != p.ID {
		return errTeamUnavailable
	}
	pin := pinFor(team, o.args[0], o.args[1])
	b, err := pin.open()
	if err != nil {
		return err
	}
	view, err := b.client.BoardSnapshot(b.address)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".board-home-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(pin)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	if o.json {
		return output(pin)
	}
	fmt.Printf("Pinned here: %s / %s shared via %s · %d goals · no Actor started\n", p.Display(), pin.Project, pin.Actor, len(view.Goals))
	return nil
}

// Keep the fallback separate from Center. In particular switching to Center
// must not replay a pinned reader's inbox or choose them as a chat partner.
func (d *harnessView) loadDirectoryBoard() {
	d.directoryBoard = nil
	if d.actorLease != nil || d.session.Owned() || d.session.ID == "ephemeral" || d.session.Mode == "Private Git copy" || d.board == nil || !d.board.integrated {
		return
	}
	path, err := pinPathAt(d.session.LaunchFolder())
	if err != nil {
		return
	}
	pin, err := privatejson.Read[boardPin](path, 2048)
	if err == nil && *pin == (boardPin{}) {
		return
	}
	if err == nil {
		d.directoryBoard, err = pin.open()
	}
	if err != nil {
		d.directoryBoard = &center{problem: "Pinned Board unavailable · check registration or re-pin"}
	}
}

func (d *harnessView) selectedBoard() *center {
	if d.directoryBoard != nil && d.actorLease == nil && d.board != nil && d.board.client == nil {
		return d.directoryBoard
	}
	return d.board
}
