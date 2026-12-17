package services

import (
	"testing"

	"manager/internal/board"
	"manager/internal/inbox"
)

type boardTestMessenger struct{ Messenger }

func (boardTestMessenger) List(string) ([]Peer, error)              { return nil, nil }
func (boardTestMessenger) Inbox(bool, *inbox.Watch) (string, error) { return "", nil }

type boardTestProvider struct{ boardTestMessenger }

func (boardTestProvider) Board(board.Input) (string, error) { return "snapshot", nil }

// Verifies: S1.7.3.
func TestOptionalBoard(t *testing.T) {
	basic, provider := boardTestMessenger{}, boardTestProvider{}
	for _, tt := range []struct {
		name             string
		backend          Messenger
		tools            []string
		invalid, exposed bool
	}{
		{"messaging only", basic, []string{"inbox"}, false, false},
		{"no board grant", provider, []string{"inbox"}, false, false},
		{"no inbox grant", provider, []string{"board"}, true, false},
		{"no provider", basic, []string{"inbox", "board"}, true, false},
		{"enabled", provider, []string{"inbox", "board"}, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, err := managerServer(tt.backend, tt.tools, nil)
			if tt.invalid {
				if err == nil || err.Error() != "board_unavailable" {
					t.Fatalf("expected board_unavailable, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := call(t.Context(), server, "board", struct{}{})
			if tt.exposed {
				if err != nil || got != "snapshot" {
					t.Fatal(got, err)
				}
			} else if err == nil {
				t.Fatal("board exposed without grant")
			}
		})
	}
}
