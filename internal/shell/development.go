package shell

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"manager/internal/project"
	"manager/internal/services"
)

// Checkout is a private connection grant. It selects a committed branch,
// optional read-only toolchains and their installed dependencies, and
// folders its commands may read.
// Satisfies: F1.21, S1.21.3.
type Checkout struct {
	ReviewPeer   string `yaml:"review_peer,omitempty" json:",omitempty"`
	Root         string `yaml:"root"`
	Branch       string `yaml:"branch"`
	Go           string `yaml:"go,omitempty"`
	Modules      string `yaml:"modules,omitempty"`
	Node         string `yaml:"node,omitempty"`
	Dependencies string `yaml:"dependencies,omitempty"`

	// Read names folders that commands in a development or review copy
	// may read at their own paths and never change. Manager knows nothing
	// of what they hold. Without it, every hash of the grant stays as it was.
	Read []string `yaml:"read,omitempty" json:",omitempty"`

	// Gate names the project's own gate, a command and its arguments as a
	// list, never a shell string, which Manager runs as the operator,
	// unsandboxed, on a review's candidate. Without it no gate runs. No
	// key of a copy, queue or approval holds it, so granting one keeps
	// them all.
	Gate []string `yaml:"gate,omitempty" json:",omitempty"`
}

// Equal reports whether two grants are the same, read folders and gate
// arguments in order. A grant with a list cannot be compared with ==.
func (d Checkout) Equal(o Checkout) bool {
	if len(d.Read) == 0 && len(o.Read) == 0 {
		d.Read, o.Read = nil, nil
	}
	if len(d.Gate) == 0 && len(o.Gate) == 0 {
		d.Gate, o.Gate = nil, nil
	}
	return reflect.DeepEqual(d, o)
}

// readUnavailable refuses one command whose read folder is not in place.
var readUnavailable = errors.New("read folder unavailable")

//go:embed development.sb
var wall string

// branchName lets an operator's branch start only with a letter or digit
// and hold only characters no shell or Git option reads specially. Its
// length is Git's to bound: a name Git cannot store fails as Git fails.
var branchName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./-]*$`)

// Valid accepts only canonical, operator-selected directories. Never
// derive a path or a branch name from task input or the source checkout.
func (d Checkout) Valid() bool {
	if runtime.GOOS != "darwin" || d.Root == "" || !branchName.MatchString(d.Branch) || strings.Contains(d.Branch, "..") {
		return false
	}
	for _, path := range []string{d.Root, d.Go, d.Node, d.Modules, d.Dependencies} {
		if path == "" {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || !filepath.IsAbs(path) || path == "/" || path != real || strings.ContainsAny(path, ":\r\n") {
			return false
		}
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	// A gate's arguments go to the program as they are, so only a NUL,
	// which no argument can hold, and an empty program are refused.
	if len(d.Gate) > 0 && d.Gate[0] == "" {
		return false
	}
	for _, arg := range d.Gate {
		if strings.ContainsRune(arg, 0) {
			return false
		}
	}
	// A read folder may be missing for a moment, so only its form is
	// checked here. Each command checks that it is in place.
	for _, path := range d.Read {
		if !filepath.IsAbs(path) || path == "/" || path != filepath.Clean(path) || strings.ContainsAny(path, ":\r\n\x00") {
			return false
		}
		// A read folder is never a second way into a folder the grant
		// already gives its own rules, such as the module cache without
		// its cache/vcs. Folders on macOS usually ignore case.
		for _, granted := range []string{d.Go, d.Node, d.Modules, d.Dependencies} {
			if granted != "" && overlaps(strings.ToLower(path), strings.ToLower(granted)) {
				return false
			}
		}
	}
	return true
}

// overlaps reports whether the clean path a is b, holds it or lies inside it.
func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// readable checks each read folder before a command: a folder at its own
// path, reached through no link. Without it the agent would fall back to
// files it can edit, so the command does not run.
func (d Checkout) readable() error {
	for _, dir := range d.Read {
		real, err := filepath.EvalSymlinks(dir)
		info, statErr := os.Lstat(dir)
		if err != nil || real != dir || statErr != nil || !info.IsDir() {
			return readUnavailable
		}
	}
	return nil
}

// Prepare an independent shallow Git repository. The host only invokes Git
// on a new directory, never in a tree the agent could have modified.
// No alternate object database, credentials, hooks, remotes or host edits.
func (d Checkout) prepare(ctx context.Context, root string) error {
	return d.prepareAt(ctx, root, "")
}

func (d Checkout) prepareAt(ctx context.Context, root, base string) error {
	if err := project.CheckHome(root); !errors.Is(err, os.ErrNotExist) {
		if base != "" {
			return unavailable
		}
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(root), ".creating-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, sub := range []string{"repo", "home", "tmp"} {
		if err := os.Mkdir(filepath.Join(tmp, sub), 0700); err != nil {
			return err
		}
	}
	ref := "refs/heads/" + d.Branch
	if base != "" {
		// The application cannot select an arbitrary commit or branch.
		if !gitObject.MatchString(base) {
			return unavailable
		}
		if _, err := d.git(ctx, "merge-base", "--is-ancestor", base, ref); err != nil {
			return unavailable
		}
		ref = base
	}
	if err := d.build(ctx, tmp, "instance/"+filepath.Base(root)[:16], ref); err != nil {
		return err
	}
	// Manager records the commit it fetched, for a review copy the
	// change's base, before the copy exists, so every copy it makes has
	// its record. A record left by a failed rename goes with the next copy.
	start, ok := fetched(tmp)
	if !ok || (base != "" && start != base) {
		return unavailable
	}
	if err := keepBase(root, start); err != nil {
		return err
	}
	return os.Rename(tmp, root)
}

// fetched reads the commit Manager's own fetch wrote in dir's new
// repository, before any command can run there.
func fetched(dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "repo", ".git", "FETCH_HEAD"))
	commit, _, found := strings.Cut(string(data), "\t")
	return commit, err == nil && found && gitObject.MatchString(commit)
}

// build makes a copy's repository in dir/repo, with dir/home as Git's
// home: a shallow fetch of ref from the grant's root on a new branch, and
// a fresh clone of the dependency tree. Host Git runs only in this new
// folder.
func (d Checkout) build(ctx context.Context, dir, branch, ref string) error {
	repo := filepath.Join(dir, "repo")
	home := filepath.Join(dir, "home")
	if err := SeedCheckout(ctx, repo, home, d.Root, ref, branch); err != nil {
		return err
	}
	if err := CheckoutGit(ctx, repo, home, "checkout", "-B", branch, "FETCH_HEAD"); err != nil {
		return err
	}
	if d.Dependencies != "" {
		apps := filepath.Join(repo, "apps")
		if info, err := os.Lstat(apps); err != nil || !info.IsDir() {
			return unavailable
		}
		// Clone the dependency tree so local package symlinks resolve
		// to this checkout. Never follow a link from the source branch.
		target := filepath.Join(apps, "node_modules")
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			return unavailable
		}
		cp := exec.CommandContext(ctx, "/bin/cp", "-cRP", d.Dependencies, target)
		cp.Env = []string{"PATH=/usr/bin:/bin"}
		if err := cp.Run(); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(repo, ".git", "info"), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte("/apps/node_modules\n"), 0600); err != nil {
			return err
		}
	}
	return nil
}

// git runs host Git in the grant's root repository, the operator's own,
// never in a copy, and answers what it prints.
func (d Checkout) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
	cmd.Dir = d.Root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_REPLACE_OBJECTS=1"}
	out, err := cmd.Output()
	return string(out), err
}

func (d Checkout) command(ctx context.Context, root string) (*exec.Cmd, error) {
	if err := d.readable(); err != nil {
		return nil, err
	}
	return d.sandbox(ctx, root, wall), nil
}

// outputs names the folder beside a copy that holds the full output of
// its commands. Outside the copy, a command may read it but never write
// it, so it cannot plant a link that Manager's own writes would follow.
func outputs(root string) string {
	return strings.TrimSuffix(root, ".dev") + ".out"
}

// tempLinks holds the short link to each copy's tmp folder.
var tempLinks = "/private/tmp"

// tempLink names a copy's link from its whole path, so that Manager can
// make it again and check it on each use. A Unix socket path on macOS
// holds at most 104 bytes, and a copy's own tmp folder is longer.
func tempLink(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(tempLinks, fmt.Sprintf("m-%x", sum[:6]))
}

// shortTemp gives a command its TMPDIR: the copy's link when nothing was
// at its name or it is still the link Manager made, else the folder's own
// path. Manager never follows or replaces anything else at the name. The
// sandbox judges a path by where the link leads, so files and sockets
// under it stay in the copy.
func shortTemp(root string) string {
	link, dir := tempLink(root), filepath.Join(root, "tmp")
	if err := os.Symlink(dir, link); err != nil && !errors.Is(err, os.ErrExist) || !ownLink(link, dir) {
		return dir
	}
	return link
}

// ownLink reports whether path is a link this user owns that leads
// exactly to target.
func ownLink(path, target string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return false
	}
	dest, err := os.Readlink(path)
	return err == nil && dest == target
}

// dropTemp removes a copy's link while it is still the one Manager made.
func dropTemp(root string) {
	if link := tempLink(root); ownLink(link, filepath.Join(root, "tmp")) {
		_ = os.Remove(link)
	}
}

// sandbox builds a command that runs a script, which its caller gives it
// on stdin, in the copy at root under profile.
func (d Checkout) sandbox(ctx context.Context, root, profile string) *exec.Cmd {
	temp, link := shortTemp(root), "/dev/null"
	paths := []string{root}
	if temp != filepath.Join(root, "tmp") {
		link = temp
		paths = append(paths, temp)
	}
	args := []string{"-D", "WORK=" + root, "-D", "OUTPUT=" + outputs(root), "-D", "TEMP=" + link}
	path := d.path()
	for key, path := range map[string]string{"GO": d.Go, "NODE": d.Node, "MODULES": d.Modules} {
		if path == "" {
			path = "/dev/null"
		}
		args = append(args, "-D", key+"="+path)
	}
	args = append(args, "-D", "RECORD="+records(root))
	// A command may read each read folder and see that the folders above
	// it exist. Nothing makes it writable. A link in it leads only to a
	// place the profile already allows.
	for i, dir := range d.Read {
		key := fmt.Sprintf("READ%d", i)
		args = append(args, "-D", key+"="+dir)
		profile += "\n(allow file-read* (subpath (param \"" + key + "\")))"
		paths = append(paths, dir)
	}
	// sh checks the metadata of each ancestor during a logical cd, and
	// realpath and mkdir -p do the same. A command may see that the
	// folders above the copy and its link exist, never what they hold.
	n := 0
	for _, from := range paths {
		for dir := filepath.Dir(from); dir != "/"; dir = filepath.Dir(dir) {
			key := fmt.Sprintf("PARENT%d", n)
			args = append(args, "-D", key+"="+dir)
			profile += "\n(allow file-read-metadata (literal (param \"" + key + "\")))"
			n++
		}
	}
	// Enter the repository only after applying the profile. The outer
	// directory is checked by the host and its parent is never writable.
	args = append(args, "-p", profile, "/bin/sh", "-c", `cd -P repo || exit 1; printf .; exec /bin/sh -s 2>&1`)
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", args...)
	cmd.Dir = root
	cmd.Env = []string{
		"PATH=" + path, "HOME=" + root + "/home", "TMPDIR=" + temp,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Manager", "GIT_AUTHOR_EMAIL=instance@localhost",
		"GIT_COMMITTER_NAME=Manager", "GIT_COMMITTER_EMAIL=instance@localhost",
		"GOPROXY=off", "GOTOOLCHAIN=local", "GOTELEMETRY=off",
		"npm_config_offline=true", "CI=1", "LANG=en_US.UTF-8",
	}
	if d.Modules != "" {
		cmd.Env = append(cmd.Env, "GOMODCACHE="+d.Modules)
	}
	return inGroup(cmd)
}

// path is a command's PATH: the grant's Node and Go toolchains, then the
// system's own folders. A development command and a gate get the same.
func (d Checkout) path() string {
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	for _, dir := range []string{d.Go, d.Node} {
		if dir != "" {
			path = dir + "/bin:" + path
		}
	}
	return path
}

// inGroup runs a command in a process group of its own. A cancelled
// command ends with its whole group at once, before a stopped tool server
// releases the workspace.
func inGroup(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return KillGroup(cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	return cmd
}

// Groups names the folder where each host or development command of this
// session lists its process group while it runs: the folder of the
// Process the session serves, under the Manager home, where no
// development command may write.
func (s *Session) Groups(dir string) {
	s.groups = dir
}

// list names a command's process group, with the boot and its leader's
// start time, in the session's folder of groups until the returned
// function is called, so that the Manager that runs the Process can end
// the group when the tool server cannot. A session outside a Process has no folder and lists
// nothing.
func (s *Session) list(pgid int) (func(), error) {
	if s.groups == "" {
		return func() {}, nil
	}
	return ListGroup(s.groups, pgid)
}

// ListGroup names a process group, with the boot and its leader's start
// time, in dir, the folder of groups of a run whose tool server lists
// itself there, until the returned function is called. A second Ctrl-C in the Manager
// that holds that run ends the group, as it ends the run's commands.
// Satisfies: S1.13.1.
func ListGroup(dir string, pgid int) (func(), error) {
	path := filepath.Join(dir, "group-"+strconv.Itoa(pgid))
	f, err := placeEntry(path, pgid, false)
	if err != nil {
		return nil, err
	}
	f.Close()
	return func() { _ = os.Remove(path) }, nil
}

// ListServer lists the calling tool server in dir, the folder of the
// Process it serves, for as long as it runs. Its entry holds the boot,
// its start time and a lock, which ends with the process, so that KillListed can
// tell a server that runs from one that has ended, whose pid may since be
// another's. The returned function takes the entry off and removes the
// folder once it is empty.
// Satisfies: S1.13.1.
func ListServer(dir string) (func(), error) {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, errUnlisted
	}
	path := filepath.Join(dir, "server-"+strconv.Itoa(os.Getpid()))
	f, err := placeEntry(path, os.Getpid(), true)
	if err != nil {
		return nil, err
	}
	return func() {
		_ = os.Remove(path)
		_ = os.Remove(dir)
		f.Close()
	}, nil
}

// serverEnd is how long KillListed waits for a tool server to end after
// its SIGKILL. The signal ends it at once; a second covers a busy machine,
// as exec's WaitDelay does for a run's pipes.
const serverEnd = time.Second

// KillListed ends with SIGKILL every tool server and command group listed
// in dir, then tidies dir as EndListed does. The servers go first, and the
// groups are read only once each server has ended, so no server can start
// or list a command after the read. A server gets the signal only while
// its entry is locked and still names its pid's process by boot and start
// time, and never an
// id that KillGroup spares. It counts the servers and the groups that got
// the signal, and the servers still running serverEnd after it. A dir
// that is a link, or that others may enter, is left as it is.
// Satisfies: S1.13.1.
func KillListed(dir string) (servers, groups, running int) {
	if !ownFolder(dir) {
		return 0, 0, 0
	}
	for _, pid := range listed(dir, "server-") {
		f, entry, ok := openEntry(filepath.Join(dir, "server-"+strconv.Itoa(pid)))
		if !ok {
			continue
		}
		free := func() bool { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
		if !free() {
			if current(pid, entry) && !spared(pid) && syscall.Kill(pid, syscall.SIGKILL) == nil {
				servers++
			}
			end := time.Now().Add(serverEnd)
			for !free() && time.Now().Before(end) {
				time.Sleep(10 * time.Millisecond)
			}
			if !free() {
				running++
			}
		}
		f.Close()
	}
	return servers, EndListed(dir), running
}

// EndListed closes dir once its run has ended. It kills each command group
// still listed, which a tool server that ended left running, takes off the
// entries of servers that have ended, and removes the folder once it is
// empty. A server still running takes off its own entry. A group gets the
// signal only while its leader is still the process its entry names by
// boot and start time, and never one that KillGroup spares. Any other
// group entry, stale, from another boot, naming no boot or not a private
// regular file, is taken off and kills nothing, as is every entry while
// Manager cannot read the boot it runs in. So recovery after a reboot,
// which reads entries an earlier boot wrote, ends nothing. So
// a process that outlives its command's leader after the tool server died
// gets no signal: once the leader has ended and been reaped, nothing
// proves the group is still that command's. A dir that is a link, or that
// others may enter, is left as it is. It counts the groups that got the
// signal.
// Satisfies: S1.13.1.
func EndListed(dir string) int {
	if !ownFolder(dir) {
		return 0
	}
	groups := 0
	for _, pgid := range listed(dir, "group-") {
		path := filepath.Join(dir, "group-"+strconv.Itoa(pgid))
		if f, entry, ok := openEntry(path); ok {
			f.Close()
			if current(pgid, entry) && KillGroup(pgid, syscall.SIGKILL) == nil {
				groups++
			}
		}
		_ = os.Remove(path)
	}
	for _, pid := range listed(dir, "server-") {
		path := filepath.Join(dir, "server-"+strconv.Itoa(pid))
		if f, _, ok := openEntry(path); ok {
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
				_ = os.Remove(path)
			}
			f.Close()
		}
	}
	_ = os.Remove(dir)
	return groups
}

// listed reads the numbers of dir's entries named prefix and a number.
// Only numbers above 1 count: kill reads -1 as every process the
// operator may signal and 0 as the caller's own group.
func listed(dir, prefix string) []int {
	entries, _ := os.ReadDir(dir)
	var ids []int
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if n, err := strconv.Atoi(rest); ok && err == nil && n > 1 {
			ids = append(ids, n)
		}
	}
	return ids
}

// errUnlisted refuses a command whose process group Manager could not list.
var errUnlisted = errors.New("the command did not run: Manager could not list its process group under the Manager home, so a second Ctrl-C could not end it; check that the home exists and is writable, then run it again")

// launch starts cmd, which inGroup made the leader of a process group of
// its own, lists that group while it runs, and only then gives it the
// script on stdin. So a command that runs is always listed: a tool server
// that dies between the start and the list closes the command's input,
// and the command ends without running any of the script. The returned
// function waits for the command to end, kills what is left of its group
// and takes the group off the list, all before it reaps the command, so
// the id stays the command's for as long as it is listed. A command whose
// group could not be listed is killed and refused with errUnlisted; any
// other error means it did not start.
// Satisfies: S1.13.1.
func (s *Session) launch(cmd *exec.Cmd, script string) (func() error, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdin = r
	err = cmd.Start()
	r.Close()
	if err != nil {
		w.Close()
		return nil, err
	}
	pgid := cmd.Process.Pid
	unlist, err := s.list(pgid)
	if err != nil {
		w.Close()
		_ = KillGroup(pgid, syscall.SIGKILL)
		_ = cmd.Wait()
		return nil, err
	}
	go func() {
		_, _ = io.WriteString(w, script)
		_ = w.Close()
	}()
	return func() error {
		awaitEnd(pgid)
		_ = KillGroup(pgid, syscall.SIGKILL)
		unlist()
		// A process that left the group may still hold the script's pipe.
		_ = w.Close()
		return cmd.Wait()
	}, nil
}

// developDeadline is a development command's default time, unless the
// model asks for another or the task has no duration limit, so a hung
// command still ends.
var developDeadline = 90 * time.Second

func (s *Session) develop(ctx context.Context, config Config, script string) (string, error) {
	if !config.Persist || !config.Checkout.Valid() || !filepath.IsAbs(config.store) {
		return "", unavailable
	}
	parent := ctx
	root := config.store + ".dev"
	head, kept := "", ""
	if s.lock == nil {
		s.config = config
		if err := s.acquire(); err != nil {
			return "", err
		}
		// Files of an earlier session go once it has released the copy,
		// apart from those of the Process this session serves.
		s.clean(outputs(root))
		// Before the deadline starts, so the command keeps all of it.
		head, kept = s.pull(parent, config)
	}
	ctx, cancel := s.commandContext(parent, developDeadline)
	defer cancel()
	s.commands++
	if config.review {
		if project.CheckHome(root) != nil {
			return "", unavailable
		}
	} else if err := config.Checkout.prepare(ctx, root); err != nil {
		return "", errors.New("development copy unavailable")
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return "", unavailable
	}
	cmd, err := config.Checkout.command(ctx, root)
	if err != nil {
		return "", err
	}
	if !config.review {
		cmd.Env = append(cmd.Env, recordEnv+"="+records(root))
	}
	base, known := config.base(ctx)
	if known {
		cmd.Env = append(cmd.Env, baseEnv+"="+base)
	}
	// A copy that its first command found behind its branch, and that is
	// still behind once any move is done, is said, to the agent after this
	// answer and to the application through Behind. A copy Manager has no
	// record of has no commit to name, so it says nothing.
	note := ""
	if head != "" && known && base != head {
		if kept == "" {
			kept = keptUnproven
		}
		s.behind.Store(&services.Copy{Base: base, Head: head, Kept: kept})
		note = behindNote(base, config.Checkout.Branch, head, kept)
	}
	out := &output{cancel: cancel, marker: true, keep: true, shown: s.call.Shown, path: filepath.Join(outputs(root), s.outputName())}
	cmd.Stdout = out
	wait, err := s.launch(cmd, script)
	if errors.Is(err, errUnlisted) {
		return "", err
	}
	if err != nil {
		return "", unavailable
	}
	err = wait()
	// Output past the limit is shortened, saved whole to its file and the
	// command runs on. Past its own deadline or outputCap it is stopped
	// with an answer, so the run goes on. Any other stop fails as before.
	answer, ok := out.result(err, ctx, parent, cmd.ProcessState.ExitCode(), s.deadline(developDeadline))
	if !ok {
		return "", errors.New("development shell stopped or command limit exceeded")
	}
	if note != "" {
		if !strings.HasSuffix(answer, "\n") {
			answer += "\n"
		}
		answer += note
	}
	return answer, nil
}

// SeedCheckout populates an empty private directory with one committed ref.
// Both the sandbox and personal task workspaces start without remotes,
// templates, submodules, shared indexes, local user config or host hooks.
func SeedCheckout(ctx context.Context, repo, home, source, ref, branch string) error {
	if err := CheckoutGit(ctx, repo, home, "init", "--template=", "-b", branch); err != nil {
		return err
	}
	if source == "" {
		return nil
	}
	return CheckoutGit(ctx, repo, home, "fetch", "--depth=1", "--no-tags", "--no-recurse-submodules", source, ref)
}

// CheckoutGit runs only in an unpublished new repo; all args come from the
// host. Never execute commands in a live, potentially edited checkout here.
func CheckoutGit(ctx context.Context, repo, home string, args ...string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
	cmd.Dir = repo
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1"}
	cmd.WaitDelay = time.Second
	return cmd.Run()
}
