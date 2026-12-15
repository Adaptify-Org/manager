package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Terminal is an operator grant for exactly one instance. The network is
// independent of the optional standalone working checkout.
// Satisfies: S1.19.2.
type Terminal struct {
	Workspace string `yaml:"workspace_id"`
	Root      string `yaml:"root,omitempty"`
	Branch    string `yaml:"branch,omitempty"`
	Network   bool   `yaml:"network,omitempty"`
	Memory    string `yaml:"memory,omitempty" json:",omitempty"`
	// CPUs, Processes and Work set the container's CPU count, process
	// count and /work size, as Memory sets its memory. Unset keeps the
	// defaults of limits.
	CPUs      int    `yaml:"cpus,omitempty" json:",omitempty"`
	Processes int    `yaml:"processes,omitempty" json:",omitempty"`
	Work      string `yaml:"work,omitempty" json:",omitempty"`
}

var instanceKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Valid checks the actual branch without executing Git in an untrusted
// directory. A linked checkout could refer to another repository's data.
func (t Terminal) Valid() bool {
	if _, _, ok := t.resources(); !ok {
		return false
	}
	if _, _, _, ok := t.limits(); !ok {
		return false
	}
	if !instanceKey.MatchString(t.Workspace) {
		return false
	}
	if t.Root == "" {
		return t.Branch == ""
	}
	if t.Root == "/" || !filepath.IsAbs(t.Root) || strings.ContainsAny(t.Root, ":,\"\n\r") ||
		!branchName.MatchString(t.Branch) || strings.Contains(t.Branch, "..") ||
		strings.EqualFold(t.Branch, "master") || strings.EqualFold(t.Branch, "main") || os.Geteuid() == 0 {
		return false
	}
	git := filepath.Join(t.Root, ".git")
	for _, path := range []string{t.Root, git} {
		real, err := filepath.EvalSymlinks(path)
		info, statErr := os.Stat(path)
		if err != nil || real != path || statErr != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return false
		}
	}
	head := filepath.Join(git, "HEAD")
	info, err := os.Lstat(head)
	// HEAD must hold the granted branch's ref line, so a longer file is
	// not read.
	want := "ref: refs/heads/" + t.Branch
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(len(want)+1) {
		return false
	}
	data, err := os.ReadFile(head)
	return err == nil && strings.TrimSuffix(string(data), "\n") == want
}

// Keep build caches out of saved notes. Temporary storage counts against
// the same memory limit as the compiler and all its children.
func (t Terminal) resources() (memory, tmp string, valid bool) {
	switch t.Memory {
	case "", "256m":
		return "256m", "32m", true
	case "512m":
		return "512m", "256m", true
	case "1g":
		return "1g", "512m", true
	case "2g":
		return "2g", "1g", true
	case "4g":
		return "4g", "2g", true
	default:
		return "", "", false
	}
}

// workSize is a tmpfs size in MiB or GiB.
var workSize = regexp.MustCompile(`^[1-9][0-9]{0,5}[mg]$`)

// limits gives the container's CPUs, processes and /work size. The
// defaults keep one shell from taking the host: one CPU, 64 processes
// against a runaway fork loop and 64 MiB of /work, which also counts
// against its memory. A grant sets each for work that needs more, up to
// the host's own CPUs.
func (t Terminal) limits() (cpus, processes int, work string, valid bool) {
	cpus, processes, work = 1, 64, "64m"
	if t.CPUs != 0 {
		cpus = t.CPUs
	}
	if t.Processes != 0 {
		processes = t.Processes
	}
	if t.Work != "" {
		work = t.Work
	}
	return cpus, processes, work, cpus > 0 && cpus <= goruntime.NumCPU() && processes > 0 && workSize.MatchString(work)
}

func (s *Session) dockerAccess() ([]string, error) {
	t := s.config.Terminal
	network, user := "none", "65534:65534"
	var mounts []string
	if t.Network {
		network = "bridge"
	}
	if t.Root != "" {
		dir, err := lockCheckout(t, s.parentCheckout)
		if err != nil {
			return nil, err
		}
		s.checkout = dir
		user = fmt.Sprintf("%d:%d", os.Geteuid(), os.Getegid())
		mounts = append(checkoutArgs(t.Root, "/repo", false), "--env", "GIT_OPTIONAL_LOCKS=0")
		if s.alias != "" {
			if !s.extra.Valid(t) || t.Network || s.config.Persist {
				return nil, unavailable
			}
			s.secondary, err = lockCheckout(s.extra.checkout(t), nil)
			if err != nil {
				return nil, err
			}
			mounts = append(mounts, checkoutArgs(s.extra.Root, "/mnt/"+s.alias, s.extra.Mode != "rw")...)
		}
	}
	uid, gid, _ := strings.Cut(user, ":")
	memory, tmp, ok := t.resources()
	cpus, processes, work, fits := t.limits()
	if !ok || !fits {
		return nil, unavailable
	}
	if memory != "256m" {
		mounts = append(mounts, "--env", "XDG_CACHE_HOME=/tmp/cache")
	}
	return append(mounts, "--network="+network, "--user", user,
		"--memory="+memory, "--memory-swap="+memory,
		fmt.Sprintf("--pids-limit=%d", processes), fmt.Sprintf("--cpus=%d", cpus),
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size="+tmp+",mode=1777",
		"--tmpfs", "/work:rw,exec,nosuid,nodev,size="+work+",uid="+uid+",gid="+gid+",mode=0700"), nil
}

func (c Config) directory() string {
	if c.Terminal.Root != "" {
		return "/repo"
	}
	return "/work"
}

// Open runs an operator's interactive shell, with the same Docker options,
// workspace lock and checkpoint as the Actor. Stop on profile revocation.
func (c Config) Open(ctx context.Context, allowed func() bool) error {
	if !c.Valid() || c.Terminal.Workspace == "" || !allowed() {
		return unavailable
	}
	s := NewSession(true)
	dir, err := os.MkdirTemp("", "manager-shell-")
	if err != nil {
		return unavailable
	}
	s.clientDir = dir
	defer os.RemoveAll(dir)
	defer s.Close()
	if err := s.start(ctx, c); err != nil {
		return err
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-tick.C:
				if !allowed() {
					cancel()
					return
				}
			}
		}
	}()
	args := []string{"exec", "-i", "--workdir", c.directory()}
	if _, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ); err == nil {
		args = append(args, "-t")
	}
	cmd := s.docker(child, append(args, s.name, "/bin/sh")...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if cmd.Run() != nil || child.Err() != nil || !allowed() {
		return errors.New("terminal closed without saving /work")
	}
	if c.Persist && s.save(child) != nil {
		return saveFailed
	}
	return nil
}
