package inbox

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

// Read accepts a missing inbox as empty. Never follow a link, read an
// oversized file or replace a damaged inbox with a fresh one.
func Read(path string) (*Queue, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return &Queue{}, nil
	}
	invalid := errors.New("inbox_unavailable")
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 || info.Mode().Perm()&0077 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, invalid
	}
	dec := json.NewDecoder(io.LimitReader(f, (64<<10)+1))
	dec.DisallowUnknownFields()
	var q *Queue
	if dec.Decode(&q) != nil || q == nil || dec.Decode(new(any)) != io.EOF ||
		q.SetWatch(q.Watch) != nil || len(q.Recent) > recentIDs || !fits(q.Entries) {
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
