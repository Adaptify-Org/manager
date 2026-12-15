package shell

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
// can never alias a runner's normal checkout.
func (c Config) Review(id string) Config {
	c.store += fmt.Sprintf("-review-%x", sha256.Sum256([]byte(id)))
	c.review = true
	return c
}

// gitWait bounds Manager's own Git work in a copy: export, staging, the
// bundle and a move. Git on a large repository on a busy machine can take
// seconds, so the bound is long and only ends a Git that hangs, which
// fails that step as it would without the bound. The fixed checks of a
// review run a project's tests, so they get the task's own time instead.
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
	// Capture, staging and the fixed checks need no read folder, so a
	// folder missing for a moment never fails them.
	d := c.Checkout
	d.Read = nil
	cmd := d.sandbox(ctx, root, script, profile)
	var buf bytes.Buffer
	cmd.Stdout = &archiveWriter{dest: &buf, cancel: cancel}
	if cmd.Start() != nil {
		return nil, unavailable
	}
	err = cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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
base=$(g rev-parse --verify 'FETCH_HEAD^{commit}')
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
	data, err := c.transfer(ctx, exportScript)
	base, rest, ok := bytes.Cut(data, []byte("\n"))
	tree, patch, end := bytes.Cut(rest, []byte("\n"))
	if err != nil || !ok || !end || !gitObject.Match(base) || !gitObject.Match(tree) {
		return Change{}, unavailable
	}
	if len(patch) == 0 {
		return Change{ID: "none"}, nil
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\n%s\n%s\n", c.Binding(), base, tree)
	sum.Write(patch)
	return Change{fmt.Sprintf("%x", sum.Sum(nil)), string(base), string(tree), patch}, nil
}

// baseEnv names, in each command's environment, the commit a capture of
// the copy counts from: the commit a regular copy was made from or last
// moved to, or in a review copy the base of the change it holds.
const baseEnv = "MANAGER_BASE"

// base reads the copy's starting commit as a move does, and Git in the
// grant's root repository confirms that the branch holds it, as staging a
// change made on it requires. Commands can write the file it comes from,
// so a commit Manager cannot confirm this way gives none, never a wrong one.
func (c Config) base(ctx context.Context) (string, bool) {
	start, ok := c.startCommit()
	if !ok {
		return "", false
	}
	if _, err := c.Checkout.git(ctx, "merge-base", "--is-ancestor", start, "refs/heads/"+c.Checkout.Branch); err != nil {
		return "", false
	}
	return start, true
}

// Stage installs a verified patch in a fresh disposable copy and returns
// its cleanup. No host Git process opens the copy after staging.
// Satisfies: S1.21.1.
func (c Config) Stage(ctx context.Context, change Change) (func(), error) {
	root := c.store + ".dev"
	if !c.review || !c.Checkout.Valid() || !filepath.IsAbs(root) || len(change.patch) == 0 ||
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
		_ = os.Remove(c.store + ".lock")
	}
	file := filepath.Join(root, "handoff.patch")
	if err := os.WriteFile(file, change.patch, 0600); err != nil {
		cleanup()
		return nil, unavailable
	}
	out, err := c.transfer(ctx, `set -eu
/usr/bin/git apply --index --binary --whitespace=nowarn ../handoff.patch
/usr/bin/git write-tree
`)
	if err != nil || string(out) != change.tree+"\n" || os.Remove(file) != nil {
		cleanup()
		return nil, unavailable
	}
	return cleanup, nil
}
