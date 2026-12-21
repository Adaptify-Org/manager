package shell

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"manager/internal/project"
)

var gitObject = regexp.MustCompile(`^[0-9a-f]{40}$`)

// A change describes the whole Git work tree relative to the original
// fetch, including commits and uncommitted edits. Only the ID goes on
// the wire. Neither the patch nor either agent's home enters the registry.
// Satisfies: S1.21.1.
type Change struct {
	ID         string
	base, tree string
	patch      []byte
}

// Binding identifies a private checkout without exposing its location.
func (c Config) Binding() string {
	if !c.Persist || !c.Checkout.Valid() || !filepath.IsAbs(c.store) || c.review {
		return ""
	}
	return filepath.Base(c.store)
}

// Review scopes the scratch copy to one process. Its lock and directory
// can never alias an instance's normal checkout.
func (c Config) Review(id string) Config {
	c.store += fmt.Sprintf("-review-%x", sha256.Sum256([]byte(id)))
	c.review = true
	return c
}

// gitWait bounds Manager's own Git work in a copy: export, staging, the
// bundle, a move and reading an older copy's start. Git on a large
// repository on a busy machine can take seconds, so the bound is long and
// only ends a Git that hangs, which fails that step as it would without
// the bound. A project's gate runs its whole check, so it gets the task's
// own time instead.
var gitWait = 30 * time.Second

// Git in either copy always runs under the development sandbox. Bound the
// transfer independently of interactive shell output and reject truncation.
func (c Config) transfer(ctx context.Context, script string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gitWait)
	defer cancel()
	return c.sandboxed(ctx, script)
}

// sandboxed runs a script in the copy under the development sandbox until
// it ends or ctx does.
func (c Config) sandboxed(ctx context.Context, script string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	root := c.store + ".dev"
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root || project.CheckHome(root) != nil {
		return nil, unavailable
	}
	profile := wall
	if !c.review {
		profile += "\n(deny file-write* (subpath (param \"WORK\")))\n(allow file-write* (subpath (string-append (param \"WORK\") \"/tmp\")))"
	}
	// Capture, staging and the bundle need no read folder, so a folder
	// missing for a moment never fails them.
	d := c.Checkout
	d.Read = nil
	cmd := d.sandbox(ctx, root, profile)
	cmd.Stdin = strings.NewReader(script)
	var buf bytes.Buffer
	cmd.Stdout = &archiveWriter{dest: &buf, cancel: cancel}
	if cmd.Start() != nil {
		return nil, unavailable
	}
	// What the script left in its group ends before the script is reaped,
	// while its id is still the group's.
	awaitEnd(cmd.Process.Pid)
	_ = KillGroup(cmd.Process.Pid, syscall.SIGKILL)
	err = cmd.Wait()
	if err != nil || ctx.Err() != nil || buf.Len() < 1 || buf.Next(1)[0] != '.' {
		return nil, unavailable
	}
	return buf.Bytes(), nil
}

// A temporary index and object directory leave staging and commits alone.
// Ignore build products and refuse to transfer common credential files or
// handoff notes. The shell's own output is untrusted until re-applied.
// exportTree prints the base and the tree; exportScript adds the patch.
const exportTree = `set -eu
tmp=$(mktemp -d "$TMPDIR/export.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
export GIT_INDEX_FILE="$tmp/index" GIT_OBJECT_DIRECTORY="$tmp/objects"
export GIT_ALTERNATE_OBJECT_DIRECTORIES="$PWD/.git/objects" GIT_NO_REPLACE_OBJECTS=1
mkdir "$GIT_OBJECT_DIRECTORY"
g() { /usr/bin/git -c core.hooksPath=/dev/null -c core.fsmonitor=false -c core.fileMode=true "$@"; }
base=${start:-$(g rev-parse --verify 'FETCH_HEAD^{commit}')}
g read-tree "$base"
g add -A -- . 2>/dev/null
for name in .env '.env.*' '*.pem' '*.key' id_rsa id_ed25519 .npmrc MEMORY.md; do
	g diff --cached --quiet --no-ext-diff --no-textconv "$base" -- ":(icase,glob)**/$name"
done
tree=$(g write-tree)
printf '%s\n%s\n' "$base" "$tree"
`

const exportScript = exportTree + `g diff --binary --full-index --cached --no-renames --no-color --no-ext-diff --no-textconv --src-prefix=a/ --dst-prefix=b/ "$base" --
`

// Capture takes the existing writer lock. It must never initialize a
// missing source or fall back to a newly configured development binding.
// Satisfies: S1.21.1.
func (c Config) Capture(ctx context.Context) (Change, error) {
	s := Session{config: c}
	if c.Binding() == "" || s.acquire() != nil {
		return Change{}, unavailable
	}
	defer s.Close()
	return c.export(ctx, "")
}

// export captures the change from start, or from the recorded base.
func (c Config) export(ctx context.Context, start string) (Change, error) {
	if start != "" && !gitObject.MatchString(start) {
		return Change{}, unavailable
	}
	data, err := c.transfer(ctx, "start="+start+"\n"+exportScript)
	base, rest, ok := bytes.Cut(data, []byte("\n"))
	tree, patch, end := bytes.Cut(rest, []byte("\n"))
	if err != nil || !ok || !end || !gitObject.Match(base) || !gitObject.Match(tree) {
		return Change{}, unavailable
	}
	if len(patch) == 0 {
		return Change{ID: "none", base: string(base), tree: string(tree)}, nil
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\n%s\n%s\n", c.Binding(), base, tree)
	sum.Write(patch)
	return Change{fmt.Sprintf("%x", sum.Sum(nil)), string(base), string(tree), patch}, nil
}

// baseEnv names, in each command's environment, the commit Manager
// recorded when it made or last moved a regular copy, or in a review copy
// the base of the change it holds.
const baseEnv = "MANAGER_BASE"

// baseFile names the file beside a copy where Manager records that commit.
// Like the folders of output and record it lies outside the copy, and the
// sandbox gives commands no access to it at all.
func baseFile(root string) string {
	return strings.TrimSuffix(root, ".dev") + ".base"
}

// keepBase replaces the record in one step with the commit, or with
// nothing, which reads as no commit.
func keepBase(root, commit string) error {
	f, err := os.CreateTemp(filepath.Dir(root), ".base-")
	if err != nil {
		return err
	}
	if commit != "" {
		_, err = f.WriteString(commit + "\n")
	}
	if problem := f.Close(); err == nil {
		err = problem
	}
	if err == nil {
		err = os.Rename(f.Name(), baseFile(root))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// readBase reads the record: its commit, or none for an empty or
// malformed file, and os.ErrNotExist without a record.
func readBase(root string) (string, error) {
	f, err := os.OpenFile(baseFile(root), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return "", nil
	}
	// A commit's 40 hex digits and the line break, then one byte more to
	// see anything after them.
	data, err := io.ReadAll(io.LimitReader(f, 42))
	commit, rest, found := strings.Cut(string(data), "\n")
	if err != nil || !found || rest != "" || !gitObject.MatchString(commit) {
		return "", nil
	}
	return commit, nil
}

// base answers the commit Manager recorded for the copy. A regular copy
// made by an earlier build has no record, so its first command takes the
// commit once from the copy's own Git file, as a move reads it, with Git
// in the grant's root repository confirming that the branch holds it.
// Manager records that commit, or none, and reads only its record after.
func (c Config) base(ctx context.Context) (string, bool) {
	root := c.store + ".dev"
	commit, err := readBase(root)
	if errors.Is(err, os.ErrNotExist) && !c.review {
		ctx, cancel := context.WithTimeout(ctx, gitWait)
		defer cancel()
		commit = ""
		if start, ok := c.startCommit(); ok {
			if _, err := c.Checkout.git(ctx, "merge-base", "--is-ancestor", start, "refs/heads/"+c.Checkout.Branch); err == nil {
				commit = start
			}
		}
		// A stop or a Git that hangs decides nothing, so a later command
		// asks again.
		if ctx.Err() != nil || keepBase(root, commit) != nil {
			return "", false
		}
	}
	return commit, commit != ""
}

// Stage installs a verified patch in a fresh disposable copy and returns
// its cleanup. No host Git process opens the copy after staging.
// Satisfies: S1.21.1.
func (c Config) Stage(ctx context.Context, change Change) (func(), error) {
	root := c.store + ".dev"
	if !c.review || !c.Checkout.Valid() || !filepath.IsAbs(root) || !gitObject.MatchString(change.tree) ||
		!gitObject.MatchString(change.base) || project.CheckHome(filepath.Dir(root)) != nil {
		return nil, unavailable
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		return nil, unavailable
	}
	if err := c.Checkout.prepareAt(ctx, root, change.base); err != nil {
		return nil, unavailable
	}
	cleanup := func() {
		dropTemp(root)
		_ = os.RemoveAll(root)
		_ = os.RemoveAll(outputs(root))
		_ = os.Remove(baseFile(root))
		_ = os.Remove(c.store + ".lock")
	}
	file := filepath.Join(root, "handoff.patch")
	if err := os.WriteFile(file, change.patch, 0600); err != nil {
		cleanup()
		return nil, unavailable
	}
	out, err := c.transfer(ctx, `set -eu
if test -s ../handoff.patch; then /usr/bin/git apply --index --binary --whitespace=nowarn ../handoff.patch; fi
/usr/bin/git write-tree
`)
	if err != nil || string(out) != change.tree+"\n" || os.Remove(file) != nil {
		cleanup()
		return nil, unavailable
	}
	return cleanup, nil
}

// Preview returns a bounded copy of the exact patch for local operator
// review. Never silently truncate a patch that could later be exported.
func (c Change) Preview() ([]byte, error) {
	if len(c.patch) > 1<<20 {
		return nil, errors.New("diff exceeds 1 MiB")
	}
	return bytes.Clone(c.patch), nil
}
