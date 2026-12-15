package volume

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Compare the committed and staged blob IDs with the same bytes we allow
// for reads. Git never receives a model argument or opens working files.
// Satisfies: F1.18.
type gitView struct {
	head, index map[string]string
}

type gitOutput struct{ data bytes.Buffer }

// Git lists at most inspectFiles files here, a few KiB; 256 KiB keeps a
// damaged repository from filling memory.
func (w *gitOutput) Write(p []byte) (int, error) {
	if w.data.Len()+len(p) > 256<<10 {
		return 0, unavailable
	}
	return w.data.Write(p)
}

func (v Storage) gitView(ctx context.Context, files []string) (gitView, error) {
	root, err := filepath.EvalSymlinks(v.Root)
	if err != nil || root != v.Root {
		return gitView{}, unavailable
	}
	meta, err := os.Lstat(filepath.Join(root, ".git"))
	if err != nil || !(meta.Mode().IsRegular() || meta.IsDir()) {
		return gitView{}, unavailable
	}
	// Listing a large repository on a busy machine can take seconds. The
	// bound only ends a Git that hangs, as the inspection fails without it.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	head, err := gitObjects(ctx, root, files, "ls-tree", "-z", "HEAD")
	if err != nil {
		return gitView{}, err
	}
	index, err := gitObjects(ctx, root, files, "ls-files", "-z", "--stage")
	return gitView{head, index}, err
}

func gitObjects(ctx context.Context, root string, files []string, args ...string) (map[string]string, error) {
	flags := []string{"--no-optional-locks", "--literal-pathspecs", "--no-replace-objects",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false"}
	flags = append(flags, args...)
	flags = append(flags, "--")
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(flags, files...)...)
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1"}
	var out gitOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, unavailable
	}
	objects := map[string]string{}
	for row := range strings.SplitSeq(out.data.String(), "\x00") {
		if row == "" {
			continue
		}
		info, name, ok := strings.Cut(row, "\t")
		fields := strings.Fields(info)
		if !ok || len(fields) != 3 {
			return nil, unavailable
		}
		if args[0] == "ls-files" && fields[2] != "0" {
			objects[name] = "conflict"
		} else if fields[0] == "100644" || fields[0] == "100755" {
			if args[0] == "ls-tree" {
				objects[name] = fields[2]
			} else {
				objects[name] = fields[1]
			}
		}
	}
	return objects, nil
}

func (g gitView) status(path, name, text string, missing bool) entry {
	head, staged := g.head[name], g.index[name]
	e := entry{Path: path, Index: "clean", Worktree: "clean"}
	switch {
	case staged == "conflict":
		e.Index, e.Worktree = "conflict", "conflict"
		return e
	case head == staged:
	case head == "":
		e.Index = "added"
	case staged == "":
		e.Index = "deleted"
	default:
		e.Index = "modified"
	}
	switch {
	case missing && staged != "":
		e.Worktree = "deleted"
	case !missing && staged == "":
		e.Worktree = "untracked"
	case !missing:
		// Git blob identity only. This digest is never used for authorization.
		h := sha1.New()
		if len(staged) == 64 {
			h = sha256.New()
		}
		fmt.Fprintf(h, "blob %d\x00%s", len(text), text)
		if fmt.Sprintf("%x", h.Sum(nil)) != staged {
			e.Worktree = "modified"
		}
	}
	return e
}
