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
	"syscall"

	"manager/internal/project"
	"manager/internal/services"
)

// NotRun is the checks word of a candidate made without a gate, because
// the project has none or the review asked for none, so that nobody reads
// its absence as a pass.
const NotRun = "not_run"

// Check stages the exact submission in a fresh review copy and makes its
// candidate commit and Git bundle there, under the development sandbox,
// before any proposed code runs, then moves the bundle outside the copy.
// Never use an agent's repository, config or index to produce a release
// artifact. With gate and a gate the grant names, the gate then runs on
// exactly that commit, its output going to file and its process group
// listed in groups, and Manager keeps the candidate only when it passes.
// Otherwise no check runs and the candidate's checks read not_run.
// Satisfies: S1.21.2.
func (c Config) Check(ctx context.Context, change Change, gate bool, file, groups string) (string, string, *services.Gate) {
	dst := c.Review("check")
	clean, err := dst.Stage(ctx, change)
	if err != nil {
		return "", "staging_failed", nil
	}
	defer clean()
	out, err := dst.transfer(ctx, makeBundle)
	if err != nil || !gitObject.Match(out) {
		return "", "diff_or_bundle_failed", nil
	}
	commit, dir, tmp := string(out), filepath.Dir(dst.store), dst.store+".bundle"
	if os.Rename(filepath.Join(dst.store+".dev", "candidate.bundle"), tmp) != nil {
		return "", "storage_failed", nil
	}
	defer os.Remove(tmp)
	if os.Chmod(tmp, 0600) != nil {
		return "", "storage_failed", nil
	}
	status, run := NotRun, (*services.Gate)(nil)
	if gate && len(c.Checkout.Gate) > 0 {
		run = c.Checkout.gate(ctx, dir, change.base, commit, tmp, file, groups)
		if !Passed(run) {
			return "", "checks_failed", run
		}
		status = "passed"
	}
	if ctx.Err() != nil || os.Rename(tmp, filepath.Join(dir, commit+".bundle")) != nil {
		return "", "storage_failed", run
	}
	return commit, status, run
}

const makeBundle = `set -eu
tree=$(/usr/bin/git write-tree)
commit=$(/usr/bin/git commit-tree "$tree" -p HEAD -m 'Private plan candidate')
/usr/bin/git update-ref refs/heads/candidate "$commit"
/usr/bin/git bundle create ../candidate.bundle refs/heads/candidate ^HEAD
printf '%s' "$commit"
`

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
