package direct

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"manager/internal/privatejson"
)

// A private, replaceable pointer to work, not a second transcript. A returned
// turn is not proof of completion. Never infer a decision, copy a prompt,
// Desk or tool output, run Git, or edit the user's files during shutdown.
type taskHandoff struct {
	Turns       int      `json:"turns_started"`
	Interrupted bool     `json:"last_turn_unfinished"`
	Observed    []string `json:"observed_changes,omitempty"`
}

func (l *TaskLease) handoffName() string {
	return fmt.Sprintf("handoff-%x.json", sha256.Sum256([]byte(l.id+"\x00"+l.identity)))
}

func (l *TaskLease) clearHandoff() error {
	err := os.Remove(filepath.Join(l.store.dir, l.handoffName()))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (l *TaskLease) priorWork() *taskHandoff {
	h, err := privatejson.Read[taskHandoff](filepath.Join(l.store.dir, l.handoffName()), 8192)
	if err != nil || h.Turns <= 0 || len(h.Observed) > 8 {
		return nil
	}
	for _, path := range h.Observed {
		if !trackable(path) || len(path) > 128 {
			return nil
		}
	}
	return h
}

// Called after the terminal has stopped and drained its worker but before
// closing the session or releasing the single writer lock. Re-reading the
// exact task avoids leaving a handoff for a replacement at the same path.
func (l *TaskLease) finishWork(undo *undoLog) error {
	tree, err := l.current()
	if err != nil {
		return err
	}
	if tree.Node(l.id).Closed {
		return l.clearHandoff()
	}
	if l.work.Turns == 0 { // browsing must not erase a previous handoff
		return nil
	}
	h := l.work
	if undo != nil {
		for i := len(undo.stack) - 1; i >= 0 && len(h.Observed) < 8; i-- {
			var paths []string
			for path := range undo.stack[i] {
				if len(path) <= 128 && trackable(path) && !slices.Contains(h.Observed, path) {
					paths = append(paths, path)
				}
			}
			slices.Sort(paths)
			h.Observed = append(h.Observed, paths[:min(8-len(h.Observed), len(paths))]...)
		}
	}
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return writeState(l.store.dir, l.handoffName(), data)
}
