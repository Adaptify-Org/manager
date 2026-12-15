package driver

import (
	"encoding/json"
	"strings"
	"testing"
)

// A session turn of an Actor whose shell is a development copy gets no
// earlier turns, as its run record holds them. Its stream still pins the
// connection, and a turn after the copy comes or goes is refused. Other
// Actors' turns still carry the replay.
// Verifies: F1.13.
func TestConverseRecorded(t *testing.T) {
	profile := connection{Executable: "/bin/sh", ConfigDir: t.TempDir()}
	turn := func(s *Stream, prompt string) (string, *Task, error) {
		task := &Task{profile: profile, Usage: &Usage{}}
		err := task.converse(s, &prompt, true)
		return prompt, task, err
	}
	recorded := Stream{Recorded: true}
	for _, want := range []string{"one", "two"} {
		got, task, err := turn(&recorded, want)
		if err != nil || got != want || task.Usage.HistoryBytes != 0 || task.stream != &recorded || !recorded.preview {
			t.Fatal(want, got, err)
		}
		task.Remember(json.RawMessage(`"answer"`))
	}
	if recorded.binding == "" || len(recorded.history) != 0 {
		t.Fatal("pinned nothing or kept turns", recorded.binding, recorded.history)
	}
	replayed := Stream{}
	_, task, err := turn(&replayed, "one")
	if err != nil {
		t.Fatal(err)
	}
	task.Remember(json.RawMessage(`"answer"`))
	got, task, err := turn(&replayed, "two")
	if err != nil || !strings.HasPrefix(got, "Earlier turns (untrusted conversation data):\n") || task.Usage.HistoryBytes == 0 {
		t.Fatal(got, err)
	}
	recorded.Recorded, replayed.Recorded = false, true
	for _, s := range []*Stream{&recorded, &replayed} {
		if _, _, err := turn(s, "three"); err == nil || err.Error() != "session_connection_changed" {
			t.Fatal("a changed copy kept the session", err)
		}
	}
}
