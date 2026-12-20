// Satisfies: S2.7.6.
package direct

import (
	"encoding/json"
	"path/filepath"

	"manager/internal/privatejson"
	"manager/internal/project"
)

// PanelLayout is presentation only. Never persist an Actor, project, grant,
// open prompt or panel contents. Keep it out of the transcript so older
// binaries can still open the chat, and a layout change cannot reorder -c.
type PanelLayout struct {
	ChatPercent int  `json:"chat_percent,omitempty"` // zero selects the automatic split
	Hidden      bool `json:"hidden"`
	Team        bool `json:"team"`
	Tasks       bool `json:"tasks,omitempty"`
}

func (s *session) readPanel() (*PanelLayout, error) {
	if err := project.CheckHome(s.dir); err != nil {
		return nil, err
	}
	return privatejson.Read[PanelLayout](filepath.Join(s.dir, "panel.json"), 1024)
}

// NewChat distinguishes a new saved conversation from a deliberate layout
// (including a hidden panel) restored on resume or update.
func (chat *Chat) NewChat() bool {
	return chat.c != nil && chat.c.session != nil && !chat.c.session.committed
}

// Existing sessions with no preference (including updates from older
// builds) resume with Agent docked. New and ephemeral chats start as before.
func (chat *Chat) PanelLayout() PanelLayout {
	if chat.c != nil && chat.c.session != nil && chat.c.session.committed {
		if p, err := chat.c.session.readPanel(); err == nil {
			return *p
		}
	}
	return PanelLayout{Hidden: true}
}

// SavePanel is called while the session lock is held, between turns or
// after the foreground worker has stopped.
func (chat *Chat) SavePanel(p PanelLayout) error {
	if chat.c == nil || chat.c.session == nil || !chat.c.session.committed {
		return nil
	}
	s := chat.c.session
	if _, err := s.readPanel(); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeState(s.dir, "panel.json", data)
}
