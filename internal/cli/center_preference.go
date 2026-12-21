// A picker confirmation is a preference, not a grant. Never persist a
// workspace ID, conversation, provider path or transient signal here.
// Satisfies: S2.7.3.
package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"manager/internal/driver"
	"manager/internal/privatejson"
	"manager/internal/project"
)

type centerPreference struct {
	Team  string `json:"team"`
	Actor string `json:"actor"`
	Work  string `json:"work,omitempty"`
	Model string `json:"model"`
	Alias string `json:"alias,omitempty"`
}

func readCenterPreference() (centerPreference, error) {
	home, err := managerHome()
	if err != nil {
		return centerPreference{}, err
	}
	if err = project.CheckHome(home); errors.Is(err, os.ErrNotExist) {
		return centerPreference{}, nil
	} else if err != nil {
		return centerPreference{}, err
	}
	pref, err := privatejson.Read[centerPreference](filepath.Join(home, "center.json"), 4096)
	if err != nil {
		return centerPreference{}, err
	}
	return *pref, nil
}

func (ch *centerChat) rememberModel() error {
	// A manually addressed board is not a reusable launch target.
	if ch.team.Kind() != "named" || ch.link != nil && !ch.key.work {
		return nil
	}
	home, err := managerHome()
	if err != nil {
		return err
	}
	if err = project.CheckHome(home); err != nil {
		return err
	}
	pref := centerPreference{Team: ch.team.Name, Actor: ch.key.actor, Model: ch.model.Model, Alias: ch.model.Alias}
	if ch.key.work {
		pref.Work = ch.key.address.Project
	}
	f, err := os.CreateTemp(home, ".center-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(pref)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(home, "center.json"))
}

// Restore only an exact model still offered by the same named registration.
func (ch *centerChat) preferredModel() {
	pref, err := readCenterPreference()
	if err != nil || ch.team.Kind() != "named" || pref.Team != ch.team.Name || pref.Actor != ch.key.actor || pref.Model == "" {
		return
	}
	choice := driver.ModelChoice{Alias: pref.Alias, Model: pref.Model}
	if slices.Contains(ch.models, choice) {
		ch.model = choice
		return
	}
	ch.model = driver.ModelChoice{}
	ch.mustChoose = true
}

func (c *center) launchPreference(pref centerPreference) {
	for i, row := range c.rows {
		if row.team.Kind() != "named" || row.team.Name != pref.Team || row.title != pref.Actor {
			continue
		}
		if pref.Work != "" {
			if !slices.Contains(row.workProjects, pref.Work) {
				break
			}
			if err := c.workBoard(row.team, pref.Actor, pref.Work); err != nil {
				c.notice = err.Error()
			}
			return
		}
		if !row.canRun {
			break
		}
		c.cursor = i
		c.openChat()
		return
	}
	c.notice = "Saved partner unavailable · choose an actor"
}

// Opening the dashboard never starts a session or opens a private copy.
func (c *center) selectPreferredActor() {
	pref, err := readCenterPreference()
	if err != nil || pref.Team == "" {
		return
	}
	for i, row := range c.rows {
		if row.team.Kind() == "named" && row.team.Name == pref.Team && row.title == pref.Actor {
			c.cursor = i
			return
		}
	}
}
