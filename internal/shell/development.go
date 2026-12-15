package shell

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"manager/internal/project"
)

// Checkout is a private connection grant. It selects a committed branch,
// optional read-only toolchains and their installed dependencies, and
// folders its commands may read.
// Satisfies: F1.21, S1.21.3.
type Checkout struct {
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
}

// Equal reports whether two grants are the same, read folders in order.
// A grant with a list cannot be compared with ==.
func (d Checkout) Equal(o Checkout) bool {
	if len(d.Read) == 0 && len(o.Read) == 0 {
		d.Read, o.Read = nil, nil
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
	for _, args := range [][]string{
		{"init", "--template=", "-b", branch},
		{"fetch", "--depth=1", "--no-tags", "--no-recurse-submodules", d.Root, ref},
		{"checkout", "-B", branch, "FETCH_HEAD"},
	} {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Join(dir, "home"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0"}
		if err := cmd.Run(); err != nil {
			return err
		}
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

func (d Checkout) command(ctx context.Context, root, script string) (*exec.Cmd, error) {
	if err := d.readable(); err != nil {
		return nil, err
	}
	return d.sandbox(ctx, root, script, wall), nil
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

func (d Checkout) sandbox(ctx context.Context, root, script, profile string) *exec.Cmd {
	temp, link := shortTemp(root), "/dev/null"
	paths := []string{root}
	if temp != filepath.Join(root, "tmp") {
		link = temp
		paths = append(paths, temp)
	}
	args := []string{"-D", "WORK=" + root, "-D", "OUTPUT=" + outputs(root), "-D", "TEMP=" + link}
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	for _, dir := range []string{d.Go, d.Node} {
		if dir != "" {
			path = dir + "/bin:" + path
		}
	}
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
	cmd.Stdin = strings.NewReader(script)
	return inGroup(cmd)
}

// inGroup runs a command in a process group of its own. A cancelled
// command ends with its whole group at once, before a stopped tool server
// releases the workspace.
func inGroup(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	return cmd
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
	if s.lock == nil {
		s.config = config
		if err := s.acquire(); err != nil {
			return "", err
		}
		// Files of an earlier session go once it has released the copy,
		// apart from those of the Process this session serves.
		s.clean(outputs(root))
		// Before the deadline starts, so the command keeps all of it.
		s.pull(parent, config)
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
	cmd, err := config.Checkout.command(ctx, root, script)
	if err != nil {
		return "", err
	}
	if !config.review {
		cmd.Env = append(cmd.Env, recordEnv+"="+records(root))
	}
	if base, ok := config.base(ctx); ok {
		cmd.Env = append(cmd.Env, baseEnv+"="+base)
	}
	out := &output{cancel: cancel, marker: true, keep: true, shown: s.call.Shown, path: filepath.Join(outputs(root), s.outputName())}
	cmd.Stdout = out
	if cmd.Start() != nil {
		return "", unavailable
	}
	err = cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	// Output past the limit is shortened, saved whole to its file and the
	// command runs on. Past its own deadline or outputCap it is stopped
	// with an answer, so the run goes on. Any other stop fails as before.
	answer, ok := out.result(err, ctx, parent, cmd.ProcessState.ExitCode(), s.deadline(developDeadline))
	if !ok {
		return "", errors.New("development shell stopped or command limit exceeded")
	}
	return answer, nil
}
