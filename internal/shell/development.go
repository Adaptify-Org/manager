package shell

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"manager/internal/project"
)

// Checkout is a private connection grant. It selects a committed branch,
// optional read-only toolchains and their installed dependencies.
// Satisfies: F1.21.
type Checkout struct {
	Root         string `yaml:"root"`
	Branch       string `yaml:"branch"`
	Go           string `yaml:"go,omitempty"`
	Modules      string `yaml:"modules,omitempty"`
	Node         string `yaml:"node,omitempty"`
	Dependencies string `yaml:"dependencies,omitempty"`
}

//go:embed development.sb
var wall string

var branchName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./-]{0,180}$`)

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
	return true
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
	repo := filepath.Join(tmp, "repo")
	branch := "runner/" + filepath.Base(root)[:16]
	ref := "refs/heads/" + d.Branch
	if base != "" {
		// The application cannot select an arbitrary commit or branch.
		if !gitObject.MatchString(base) {
			return unavailable
		}
		check := exec.CommandContext(ctx, "/usr/bin/git", "merge-base", "--is-ancestor", base, ref)
		check.Dir = d.Root
		check.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_REPLACE_OBJECTS=1"}
		if check.Run() != nil {
			return unavailable
		}
		ref = base
	}
	for _, args := range [][]string{
		{"init", "--template=", "-b", branch},
		{"fetch", "--depth=1", "--no-tags", "--no-recurse-submodules", d.Root, ref},
		{"checkout", "-B", branch, "FETCH_HEAD"},
	} {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + filepath.Join(tmp, "home"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0"}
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
	return os.Rename(tmp, root)
}

func (d Checkout) command(ctx context.Context, root, script string) *exec.Cmd {
	return d.sandbox(ctx, root, script, wall)
}

// outputs names the folder beside a copy that holds the full output of
// its commands. Outside the copy, a command may read it but never write
// it, so it cannot plant a link that Manager's own writes would follow.
func outputs(root string) string {
	return strings.TrimSuffix(root, ".dev") + ".out"
}

func (d Checkout) sandbox(ctx context.Context, root, script, profile string) *exec.Cmd {
	args := []string{"-D", "WORK=" + root, "-D", "OUTPUT=" + outputs(root)}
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
	// sh checks the metadata of each ancestor during a logical cd.
	for dir, n := filepath.Dir(root), 0; dir != "/"; dir, n = filepath.Dir(dir), n+1 {
		key := fmt.Sprintf("PARENT%d", n)
		args = append(args, "-D", key+"="+dir)
		profile += "\n(allow file-read-metadata (literal (param \"" + key + "\")))"
	}
	// Enter the repository only after applying the profile. The outer
	// directory is checked by the host and its parent is never writable.
	args = append(args, "-p", profile, "/bin/sh", "-c", `cd -P repo || exit 1; printf .; exec /bin/sh -s 2>&1`)
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", args...)
	cmd.Dir = root
	cmd.Env = []string{
		"PATH=" + path, "HOME=" + root + "/home", "TMPDIR=" + root + "/tmp",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Manager", "GIT_AUTHOR_EMAIL=runner@localhost",
		"GIT_COMMITTER_NAME=Manager", "GIT_COMMITTER_EMAIL=runner@localhost",
		"GOPROXY=off", "GOTOOLCHAIN=local", "GOTELEMETRY=off",
		"npm_config_offline=true", "CI=1", "LANG=en_US.UTF-8",
	}
	if d.Modules != "" {
		cmd.Env = append(cmd.Env, "GOMODCACHE="+d.Modules)
	}
	cmd.Stdin = strings.NewReader(script)
	// A cancelled command ends with its whole group at once, before a
	// stopped tool server releases the workspace.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	return cmd
}

// developDeadline bounds each development command unless the effective
// duration is unlimited.
var developDeadline = 90 * time.Second

func (s *Session) develop(ctx context.Context, config Config, script string) (string, error) {
	if !config.Persist || !config.Checkout.Valid() || !filepath.IsAbs(config.store) {
		return "", unavailable
	}
	parent := ctx
	ctx, cancel := s.commandContext(ctx, developDeadline)
	defer cancel()
	root := config.store + ".dev"
	if s.lock == nil {
		s.config = config
		if err := s.acquire(); err != nil {
			return "", err
		}
		// Files of an earlier session go once it has released the copy,
		// apart from those of the Process this session serves.
		s.clean(outputs(root))
		prune(records(root), s.record.name)
	}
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
	cmd := config.Checkout.command(ctx, root, script)
	if !config.review {
		cmd.Env = append(cmd.Env, recordEnv+"="+records(root))
	}
	out := &output{cancel: cancel, marker: true, keep: true, path: filepath.Join(outputs(root), s.outputName())}
	cmd.Stdout = out
	if cmd.Start() != nil {
		return "", unavailable
	}
	err = cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	// Output past the limit is shortened, saved whole to its file and the
	// command runs on. Past its own deadline or outputCap it is stopped
	// with an answer, so the run goes on. Any other stop fails as before.
	answer, ok := out.result(err, ctx, parent, cmd.ProcessState.ExitCode(), developDeadline)
	if !ok {
		return "", errors.New("development shell stopped or command limit exceeded")
	}
	return answer, nil
}
