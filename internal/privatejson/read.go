// Package privatejson reads Manager's owner-only state without following links.
// It bounds the inbox and shared board input before decoding either one.
// Satisfies: S1.7.2, S1.7.3.
package privatejson

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

// Read returns empty state for a missing file. Refuse unsafe, oversized
// and malformed files so a later write cannot silently reset them.
func Read[T any](path string, limit int64) (*T, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return new(T), nil
	}
	invalid := errors.New("private state unavailable")
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || info.Mode().Perm()&0077 != 0 ||
		info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, invalid
	}
	dec := json.NewDecoder(io.LimitReader(f, limit+1))
	dec.DisallowUnknownFields()
	var state *T
	if dec.Decode(&state) != nil || state == nil || dec.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	return state, nil
}
