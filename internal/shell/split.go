// Round-trip a private working tree without applying a helper’s edits.
// Satisfies: S1.21.6.
package shell

import (
	"context"
	"crypto/rand"
	"encoding/base64"
)

// Split holds the existing session's writer lock across the round trip. The
// untrusted patch is data in the parent's sandbox, never an implicit edit.
// Satisfies: S1.21.6.
func (s *Session) Split(ctx context.Context, c Config, work func(Change) ([]byte, error)) (string, error) {
	if !s.mu.TryLock() {
		return "", busyWorkspace
	}
	defer s.mu.Unlock()
	if s.closed || s.lock == nil || !s.config.Equal(c) || c.Binding() == "" {
		return "", unavailable
	}
	start, err := c.export(ctx, "")
	if err != nil {
		return "", err
	}
	patch, err := work(start)
	if err != nil || len(patch) == 0 {
		return "", err
	}
	// Do not open files under a runner-controlled home on the host. A fixed
	// command receives only base64, not a path or script supplied by the peer.
	name := "split-" + rand.Text() + ".patch"
	script := `set -eC
umask 077
/usr/bin/base64 -D >"$HOME/` + name + `" <<'PATCH'
` + base64.StdEncoding.EncodeToString(patch) + `
PATCH
`
	out, err := s.develop(ctx, c, script)
	if err != nil || out != "exit=0\n" {
		return "", unavailable
	}
	return "$HOME/" + name, nil
}

// Contribution exports only the helper's delta from the original staged
// tree, even if it committed or changed its index. Bound the return trip.
func (c Config) Contribution(ctx context.Context, start Change) ([]byte, error) {
	if !c.review || !gitObject.MatchString(start.tree) {
		return nil, unavailable
	}
	result, err := c.export(ctx, start.tree)
	if err != nil || result.base != start.tree || len(result.patch) > 1<<20 {
		return nil, unavailable
	}
	return result.patch, nil
}
