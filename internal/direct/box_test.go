package direct

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBoxSnapshot(t *testing.T) {
	cwd := t.TempDir()
	snap := orientationAt(cwd, time.Date(2026, 1, 1, 12, 30, 0, 0, time.FixedZone("example", 3600)))
	var s struct {
		Box boxInfo `json:"box"`
	}
	if i := strings.IndexByte(snap, '{'); i < 0 || json.Unmarshal([]byte(snap[i:]), &s) != nil {
		t.Fatal("bad snapshot")
	}
	b := s.Box
	if b.Deadline != "2026-01-01T11:30:00Z" || b.Arch != runtime.GOARCH || b.CPUs < 1 || b.Free == "" || b.Writable == nil || !*b.Writable {
		t.Fatalf("unexpected box: %+v", b)
	}
	if strings.Contains(orientation(cwd), "turn_deadline_utc") {
		t.Fatal("invented deadline")
	}
	if runtime.GOOS == "darwin" && (b.RAM == "" || b.Memory != "") {
		t.Fatal("physical memory is not a quota")
	}
	data, _ := json.Marshal(inspectBox(cwd, time.Time{}))
	t.Log(string(data))
}

func TestBoxModelInput(t *testing.T) {
	cwd := t.TempDir()
	c, n := testEngine(t, func(i int, body string) string {
		if i == 1 && (!strings.Contains(body, "manager_arch") || !strings.Contains(body, "turn_deadline_utc")) {
			t.Error("missing first-turn box data")
		}
		return doneReply
	})
	c.live = true
	c.cwd = cwd
	c.attachShell(c.Boundaries.TranscriptDir, "$MANAGER_TRANSCRIPT", "test", func(context.Context, string) (string, error) { t.Error("unexpected shell invocation"); return "", nil })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if _, err := c.submitEngine(ctx, "hello"); err != nil || n.Load() != 1 {
		t.Fatal(err, n.Load())
	}
}
