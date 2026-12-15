// Checked Git candidates for private plan runs.
// Satisfies: S1.21.2.
package shell

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"manager/internal/project"
)

// NotRun is the checks word of a candidate made without the fixed checks,
// so that nobody reads their absence as a pass.
const NotRun = "not_run"

// Check the exact submission in a fresh sandbox. Make a Git bundle before
// any proposed code runs and move it outside the sandbox. Never use an
// agent's repository, config or index to produce a release artifact.
// Without fixed, no check runs, Git's own check included, and the bundle
// is made from the same staged tree.
// Satisfies: S1.21.2.
func (c Config) Check(ctx context.Context, change Change, fixed bool) (string, string) {
	dst := c.Review("check")
	clean, err := dst.Stage(ctx, change)
	if err != nil {
		return "", "staging_failed"
	}
	defer clean()
	if !fixed {
		return dst.bundle(ctx, false, nil, NotRun)
	}
	files, err := dst.transfer(ctx, "/usr/bin/git diff --cached --name-only -z")
	if err != nil {
		return "", "paths_failed"
	}
	checks, ok := candidateChecks(files)
	if !ok {
		return "", "unsupported_path"
	}
	return dst.bundle(ctx, true, checks, "passed")
}

// gitCheck is the first of the fixed checks. Git refuses trailing
// whitespace, a space before a tab in an indent, blank lines at the end of
// a file and leftover conflict markers, so a candidate asked for without
// the fixed checks is made without it too.
const gitCheck = "/usr/bin/git diff --cached --check\n"

const makeBundle = `tree=$(/usr/bin/git write-tree)
commit=$(/usr/bin/git commit-tree "$tree" -p HEAD -m 'Private plan candidate')
/usr/bin/git update-ref refs/heads/candidate "$commit"
/usr/bin/git bundle create ../candidate.bundle refs/heads/candidate ^HEAD
printf '%s' "$commit"
`

// bundle answers the candidate and status once checks pass and the bundle
// is stored. With fixed, Git's own check runs before the bundle is made.
func (c Config) bundle(ctx context.Context, fixed bool, checks []string, status string) (string, string) {
	script := "set -eu\n"
	if fixed {
		script += gitCheck
	}
	out, err := c.transfer(ctx, script+makeBundle)
	if err != nil || !gitObject.Match(out) {
		return "", "diff_or_bundle_failed"
	}
	dir := filepath.Dir(c.store)
	tmp := c.store + ".bundle"
	if os.Rename(filepath.Join(c.store+".dev", "candidate.bundle"), tmp) != nil {
		return "", "storage_failed"
	}
	defer os.Remove(tmp)
	if os.Chmod(tmp, 0600) != nil {
		return "", "storage_failed"
	}
	for _, cmd := range checks {
		if _, err := c.sandboxed(ctx, cmd); err != nil {
			return "", "checks_failed"
		}
	}
	if ctx.Err() != nil || os.Rename(tmp, filepath.Join(dir, string(out)+".bundle")) != nil {
		return "", "storage_failed"
	}
	return string(out), status
}

var (
	candidateUnavailable = errors.New("candidate_unavailable")
	fileInvalid          = errors.New("file_invalid")
	fileInManagerHome    = errors.New("file_in_manager_home")
	fileExists           = errors.New("file_exists")
	writeFailed          = errors.New("write_failed")
)

// The header of a stored bundle is short. Its prerequisite line ends in
// the base commit's subject, so bound the read and refuse a longer header.
const bundleHeader = 64 << 10

// workspaces holds each copy, its lock and every stored candidate.
func workspaces(home string) string { return filepath.Join(home, "workspaces") }

// A Handover is one stored candidate bundle, opened once and checked before
// any of its bytes are used. Only its base commit and its bytes leave
// Manager. The base commit's subject in its header never does.
// Satisfies: S1.21.2.
type Handover struct {
	Base string
	file interface {
		io.ReaderAt
		io.Closer
	}
	size int64
}

// OpenCandidate opens the bundle a passing check stored for this commit,
// the way snapshot opens a save. The caller first confirms that a
// succeeded review recorded the commit. No Git runs on the file.
func OpenCandidate(home, commit string) (*Handover, error) {
	dir := workspaces(home)
	if !gitObject.MatchString(commit) || project.CheckHome(dir) != nil {
		return nil, candidateUnavailable
	}
	f, err := os.OpenFile(filepath.Join(dir, commit+".bundle"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, candidateUnavailable
	}
	info, err := f.Stat()
	base, ok := "", false
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 &&
		info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) {
		base, ok = bundleBase(f, info.Size(), commit)
	}
	if !ok {
		f.Close()
		return nil, candidateUnavailable
	}
	return &Handover{Base: base, file: f, size: info.Size()}, nil
}

// Accept exactly the header makeBundle writes: the v2 signature, the base
// as the one prerequisite, the candidate branch at this commit, a blank
// line and the pack. Git writes a space after the base ID even when the
// subject is empty.
func bundleBase(f io.ReaderAt, size int64, commit string) (string, bool) {
	head := make([]byte, min(size, bundleHeader))
	if _, err := f.ReadAt(head, 0); err != nil {
		return "", false
	}
	lines := bytes.SplitN(head, []byte("\n"), 5)
	if len(lines) != 5 || string(lines[0]) != "# v2 git bundle" || string(lines[2]) != commit+" refs/heads/candidate" ||
		len(lines[3]) != 0 || !bytes.HasPrefix(lines[4], []byte("PACK")) {
		return "", false
	}
	base := lines[1]
	if len(base) < 42 || base[0] != '-' || base[41] != ' ' || !gitObject.Match(base[1:41]) {
		return "", false
	}
	return string(base[1:41]), true
}

// Save copies the open bundle to a new private file at path, outside the
// Manager home. It never follows a link or replaces a file, and removes a
// partial copy only while that copy is still the file it created.
func (h *Handover) Save(path string, home os.FileInfo) (int64, error) {
	parent := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(parent)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || err != nil || real != parent {
		return 0, fileInvalid
	}
	// Compare files, not names: a volume may ignore case.
	for dir := parent; ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil {
			return 0, fileInvalid
		}
		if os.SameFile(info, home) {
			return 0, fileInManagerHome
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if errors.Is(err, os.ErrExist) || errors.Is(err, syscall.ELOOP) {
		return 0, fileExists
	}
	if err != nil {
		return 0, writeFailed
	}
	n, err := io.Copy(f, io.NewSectionReader(h.file, 0, h.size))
	if err == nil {
		err = f.Sync()
	}
	// Only the open file can say which file is ours, so ask it before Close.
	created, unknown := f.Stat()
	if problem := f.Close(); err == nil {
		err = problem
	}
	if err != nil || n != h.size {
		if now, problem := os.Lstat(path); unknown == nil && problem == nil && os.SameFile(created, now) {
			_ = os.Remove(path)
		}
		return 0, writeFailed
	}
	return n, nil
}

// Close releases the stored bundle.
func (h *Handover) Close() error { return h.file.Close() }

// Only fixed checks over simple relative paths. Any project code they run
// inherits the same offline development sandbox as the original executor.
var checkPath = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)

func candidateChecks(files []byte) ([]string, bool) {
	commands := map[string]bool{}
	packages := map[string][]string{}
	if len(files) < 2 || files[len(files)-1] != 0 {
		return nil, false
	}
	for _, raw := range bytes.Split(files[:len(files)-1], []byte{0}) {
		path := string(raw)
		if !checkPath.Match(raw) || !filepath.IsLocal(path) || filepath.Clean(path) != path {
			return nil, false
		}
		switch filepath.Ext(path) {
		case ".go":
			dir := filepath.Dir(path)
			test := strings.TrimSuffix(strings.TrimSuffix(path, ".go"), "_test") + "_test.go"
			packages[dir] = append(packages[dir], "./"+test)
		case ".mod", ".sum":
			commands["go test -count=1 ./..."] = true
		case ".sh":
			commands["if test -f ./"+path+"; then /bin/sh -n ./"+path+"; fi"] = true
		case ".ts", ".tsx":
			parts := strings.Split(path, "/")
			if len(parts) < 3 || parts[0] != "apps" {
				return nil, false
			}
			commands["apps/node_modules/.bin/tsc --noEmit -p apps/"+parts[1]] = true
		case ".js", ".mjs", ".cjs":
			commands["if test -f ./"+path+"; then node --check ./"+path+"; fi"] = true
		}
	}
	for dir, tests := range packages {
		commands[goChecks("./"+dir, tests)] = true
	}
	var checks []string
	for command := range commands {
		checks = append(checks, command)
	}
	sort.Strings(checks)
	return checks, true
}

// Host integration tests may depend on services outside this sandbox.
// Vet the entire package, then select tests from affected files. Only
// identifier characters enter the regex. No repository text becomes shell
// syntax. A failed test can never trigger a retry with a narrower filter.
func goChecks(dir string, tests []string) string {
	return "set -eu\npkg=" + dir + "\nset -- " + strings.Join(tests, " ") + `
go vet "$pkg"
pattern=""
for file in "$@"; do
  if test -f "$file"; then
    names=$(/usr/bin/awk '/^func Test[A-Za-z0-9_]+\(/ {
      sub(/^func /, ""); sub(/\(.*/, ""); print
    }' "$file")
    for name in $names; do pattern="${pattern:+$pattern|}$name"; done
  fi
done
if test -z "$pattern"; then
  go test -count=1 "$pkg"
else
  result=$(go test -v -count=1 -run "^($pattern)$" "$pkg")
  printf '%s\n' "$result" | /usr/bin/grep -q '^--- PASS: Test'
fi
`
}
