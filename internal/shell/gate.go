// A project's own gate, run on a review's candidate outside any sandbox.
// Satisfies: S1.21.2.
package shell

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"manager/internal/services"
)

// gateLock names the file, in a project home's workspaces folder, whose
// lock lets one gate run at a time there. A gate is a project's whole
// check, which uses the whole machine: a second one beside it would slow
// both and could fail a test on timing that passes alone.
const gateLock = "gate.lock"

// gatePoll is how often a gate that waits for another tries the lock
// again. A gate runs for minutes, so a tenth of a second adds nothing a
// caller notices to its wait, at ten tries a second.
const gatePoll = 100 * time.Millisecond

// gateEntry names the file in a gate's folder that names the entry that
// lists the gate's process group, written before that entry, so that
// recovery can tell from the entry whether the gate is over.
const gateEntry = "group"

// Passed reports whether a gate ran and exited 0 before its deadline.
func Passed(g *services.Gate) bool {
	return g != nil && g.Ran && !g.TimedOut && g.Exit != nil && *g.Exit == 0
}

// gate runs the grant's gate on the candidate commit, which the bundle
// holds on top of base, in a new folder under dir that no sandbox can
// reach: Manager builds it as it builds a fresh copy, fetches the
// candidate from the bundle and checks it out, then runs the gate's
// arguments from the folder's root as the operator, without a sandbox and
// never as shell text, in a process group of its own, until it ends or
// ctx does. Its environment is fixed: PATH of the grant's toolchains and
// the system's folders, the operator's own HOME, a private TMPDIR and the
// grant's module cache. Nothing of Manager's own environment or of a request
// enters it. All the gate writes goes to file, up to outputCap, and its
// end to the result. The folder and all in it go afterwards. One gate
// runs at a time per project home, and the next waits within its own
// deadline. While it runs, its process group is listed in groups, the
// folder of groups of the run it serves, as a command's is, so a second
// Ctrl-C in the Manager that holds the run, or recovery after that
// Manager ended, ends the group; a gate that cannot be listed there is
// ended before it is reaped and counts as not run. Its folder names that
// entry first, so SweepGates can tell, after a Manager that ended before
// its cleanup, whether the gate is over. Without groups, as in a unit
// test, nothing is listed.
func (d Checkout) gate(ctx context.Context, dir, base, commit, bundle, file, groups string) *services.Gate {
	result := &services.Gate{}
	deadline := func() bool { return errors.Is(ctx.Err(), context.DeadlineExceeded) }
	unlock, err := lockGate(ctx, filepath.Join(dir, gateLock))
	if err != nil {
		result.TimedOut = deadline()
		result.Waited = result.TimedOut
		return result
	}
	defer unlock()
	account, err := user.Current()
	if err != nil || !filepath.IsAbs(account.HomeDir) {
		return result
	}
	folder, err := os.MkdirTemp(dir, ".gate-")
	if err != nil {
		return result
	}
	defer removeTree(folder)
	for _, sub := range []string{"repo", "home", "tmp"} {
		if os.Mkdir(filepath.Join(folder, sub), 0700) != nil {
			return result
		}
	}
	repo := filepath.Join(folder, "repo")
	if d.build(ctx, folder, "gate", base) != nil || place(ctx, folder, bundle, commit) != nil {
		result.TimedOut = deadline()
		return result
	}
	program := d.program(repo)
	if program == "" {
		return result
	}
	cmd := heldGate(ctx, program, d.Gate[1:])
	cmd.Dir = repo
	cmd.Env = []string{"PATH=" + d.path(), "HOME=" + account.HomeDir, "TMPDIR=" + filepath.Join(folder, "tmp")}
	if d.Modules != "" {
		cmd.Env = append(cmd.Env, "GOMODCACHE="+d.Modules)
	}
	out := &gateOutput{}
	if file != "" {
		out.file, _ = os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	}
	defer out.close()
	cmd.Stdout, cmd.Stderr = out, out
	inGroup(cmd)
	// The gate starts held, in this order: heldGate's helper starts as
	// the leader of the gate's process group and waits on its input; the
	// folder names the group's entry and the entry lists the group; only
	// then does the helper get its release and become the gate. So a
	// Manager that ends at any point before the release, its lock gone
	// with it, leaves a helper whose input ends, and which exits without
	// running the gate: a folder without its entry's name, or whose entry
	// is gone, holds a gate that never ran or whose group recovery ended,
	// and SweepGates may remove it. After the release the gate is listed,
	// and recovery ends its group before it removes the folder.
	r, w, err := os.Pipe()
	if err != nil {
		return result
	}
	defer w.Close()
	cmd.Stdin = r
	err = cmd.Start()
	r.Close()
	if err != nil {
		return result
	}
	end := func() *services.Gate {
		w.Close()
		_ = KillGroup(cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		return result
	}
	if groups != "" {
		entry := filepath.Join(groups, "group-"+strconv.Itoa(cmd.Process.Pid))
		err := os.WriteFile(filepath.Join(folder, gateEntry), []byte(entry), 0600)
		var unlist func()
		if err == nil {
			unlist, err = ListGroup(groups, cmd.Process.Pid)
		}
		if err != nil {
			return end()
		}
		// The entry goes once the group has ended and its leader is
		// reaped.
		defer unlist()
	}
	if releaseGate(w) != nil {
		return end()
	}
	result.Ran = true
	// What the gate left in its group ends before the gate is reaped,
	// while its id is still the group's.
	awaitEnd(cmd.Process.Pid)
	_ = KillGroup(cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Wait()
	result.Output, result.Bytes = out.end(), out.size
	if result.TimedOut = deadline(); !result.TimedOut && ctx.Err() == nil && cmd.ProcessState.Exited() {
		code := cmd.ProcessState.ExitCode()
		result.Exit = &code
	}
	return result
}

// gateHelper is the script of the helper that holds a gate until its
// release: one line on its input. It never reads the gate's arguments as
// text: they are its positional parameters, the gate's program first, and
// exec passes them on one for one, so quotes, dollar signs, stars and
// leading dashes reach the program as the operator wrote them. Without a
// release, at the end of its input, it exits 125 and runs nothing. The
// gate gets no input: its stdin is /dev/null.
const gateHelper = `IFS= read -r release || exit 125; exec -- "$@" </dev/null`

// heldGate is the command that runs program with args once released by
// releaseGate on its stdin. The helper is /bin/sh -c gateHelper, with
// "gate" as its $0, then program and args. The program's argv[0] is its
// path, and the helper's shell adds PWD, SHLVL and _ to its environment,
// as any shell does for what it runs.
func heldGate(ctx context.Context, program string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "/bin/sh")
	cmd.Args = append([]string{"/bin/sh", "-c", gateHelper, "gate", program}, args...)
	return cmd
}

// releaseGate lets the helper on the other end of w become the gate, and
// closes w. An error means the helper did not get its release.
func releaseGate(w *os.File) error {
	_, err := w.Write([]byte("\n"))
	if closed := w.Close(); err == nil {
		err = closed
	}
	return err
}

// SweepGates removes the folders, with the candidate checked out and the
// private TMPDIR in each, that gates left in home's workspaces folder
// when the Manager that ran them ended before its cleanup. Only a gate
// that is over loses its folder, and that is read from two facts. First
// the gate lock, which a gate holds as long as its folder exists, in
// whichever Manager on this home runs it: SweepGates takes it without
// waiting, and while another holds it removes nothing. Then, with the
// lock, each folder is one whose Manager ended, and it goes only when no
// entry lists its gate's group any more: recovery ended that group and
// took its entry off, or the group was never listed. A gate starts held
// until it is listed, so a group never listed ran no gate. A folder whose
// entry is still there stays for a later recovery. It counts the folders
// removed. A folder that is a link or that others may enter is left.
// Satisfies: S1.21.2.
func SweepGates(home string) int {
	dir := workspaces(home)
	if !ownFolder(dir) {
		return 0
	}
	f, err := os.OpenFile(filepath.Join(dir, gateLock), os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return 0
	}
	entries, _ := os.ReadDir(dir)
	removed := 0
	for _, e := range entries {
		folder := filepath.Join(dir, e.Name())
		if !strings.HasPrefix(e.Name(), ".gate-") || !ownFolder(folder) {
			continue
		}
		if data, err := os.ReadFile(filepath.Join(folder, gateEntry)); err == nil {
			entry := string(data)
			if _, err := os.Lstat(entry); filepath.IsAbs(entry) && strings.HasPrefix(filepath.Base(entry), "group-") && err == nil {
				continue
			}
		}
		removeTree(folder)
		removed++
	}
	return removed
}

// lockGate takes the project home's gate lock, waiting for it until ctx
// ends. The lock goes with the returned function, and with Manager: the
// gate never inherits it.
func lockGate(ctx context.Context, path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(gatePoll):
		}
	}
}

// place fetches the candidate from the bundle into the folder's new
// repository, which holds its base, and checks out exactly that commit.
// Host Git runs only in this folder, with no settings, hooks or filters
// but Manager's.
func place(ctx context.Context, folder, bundle, commit string) error {
	repo := filepath.Join(folder, "repo")
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Join(folder, "home"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0"}
	for _, args := range [][]string{
		{"fetch", "-q", "--no-tags", bundle, "refs/heads/candidate"},
		{"checkout", "-q", "--detach", commit},
	} {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Dir, cmd.Env = repo, env
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", "rev-parse", "--verify", "HEAD")
	cmd.Dir, cmd.Env = repo, env
	head, err := cmd.Output()
	if err != nil || string(head) != commit+"\n" {
		return unavailable
	}
	return nil
}

// program finds the gate's program: an absolute path as it is, a path
// with a slash in it from the folder's root, and a bare name in the
// gate's own PATH, never Manager's.
func (d Checkout) program(repo string) string {
	name := d.Gate[0]
	switch {
	case filepath.IsAbs(name):
		return name
	case strings.Contains(name, "/"):
		return filepath.Join(repo, name)
	}
	for _, dir := range filepath.SplitList(d.path()) {
		path := filepath.Join(dir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return path
		}
	}
	return ""
}

// removeTree removes a gate's folder. The gate ran as the operator and may
// have left folders it cannot write, as Go's module cache does, so each
// folder, reached through no link, becomes writable first.
func removeTree(dir string) {
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

// gateOutput takes all a gate writes: its first outputCap bytes to the
// operator's file, as a development command's file keeps them, and its
// last limit bytes, the shell tool's own bound, for the result. It never
// fails a write, so a full disk never stops a gate.
type gateOutput struct {
	file *os.File
	kept int64
	size int64
	tail []byte
}

func (w *gateOutput) Write(data []byte) (int, error) {
	w.size += int64(len(data))
	if w.file != nil && w.kept < outputCap {
		n, err := w.file.Write(data[:min(int64(len(data)), outputCap-w.kept)])
		w.kept += int64(n)
		if err != nil {
			w.close()
		}
	}
	w.tail = append(w.tail, data...)
	// Hold at most twice the bound, so a long gate costs little memory.
	if len(w.tail) > 2*limit {
		w.tail = append([]byte(nil), w.tail[len(w.tail)-limit:]...)
	}
	return len(data), nil
}

// end is the last limit bytes, from the start of a character.
func (w *gateOutput) end() string {
	end := w.tail[max(0, len(w.tail)-limit):]
	for i := 0; i < utf8.UTFMax-1 && len(end) > 0 && !utf8.RuneStart(end[0]); i++ {
		end = end[1:]
	}
	return string(bytes.Clone(end))
}

func (w *gateOutput) close() {
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
}
