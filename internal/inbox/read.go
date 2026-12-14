package inbox

import (
	"errors"

	"manager/internal/privatejson"
)

// Read accepts a missing inbox as empty. Never follow a link, read an
// oversized file or replace a damaged inbox with a fresh one.
func Read(path string) (*Queue, error) {
	q, err := privatejson.Read[Queue](path, 64<<10)
	invalid := errors.New("inbox_unavailable")
	if err != nil || q.SetWatch(q.Watch) != nil || len(q.Recent) > recentIDs || !fits(q.Entries) {
		return nil, invalid
	}
	seen := map[string]bool{}
	for _, e := range q.Entries {
		if !e.Update.valid() || e.Since.IsZero() || seen[e.Update.ID] {
			return nil, invalid
		}
		seen[e.Update.ID] = true
	}
	return q, nil
}
