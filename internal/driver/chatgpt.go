package driver

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// A Docker Agent account's ChatGPT sign-in lives in a reserved subfolder of
// its login folder. The engine keeps the sign-in in its config folder, which
// it cannot split: it also loads settings, hooks and an env file from there.
// So an engine that serves a chatgpt/ model, and only such an engine, gets
// this subfolder as its config folder, and Manager keeps it holding nothing
// but the engine's own files. The names are Docker Agent v1.171.0's.
const (
	chatgptFolder = "chatgpt"
	chatgptAuth   = "chatgpt-auth.json"
)

// chatgptKept is everything a headless run and the sign-in write into the
// config folder: the sign-in (pkg/chatgpt), the first-run marker
// (cmd/root/root.go) and the install's id (pkg/userid).
var chatgptKept = []string{chatgptAuth, ".cagent_first_run", "user-uuid"}

// chatgptRefresh is the temporary sibling a live engine writes a refreshed
// sign-in to before renaming it over the file: natefinch/atomic v1.0.1 makes
// it with os.CreateTemp on the file's own name, which appends the decimal of
// a random uint32.
var chatgptRefresh = regexp.MustCompile(`^chatgpt-auth\.json[0-9]{1,10}$`)

var (
	errUnsafe  = fail("connection_unsafe", "signin_folder")
	errUnclean = errors.New("login_folder_unclean")
	// errSetup is a sign-in setup Manager could not start: it had no
	// temporary folder for it, or the engine would not run.
	errSetup = fail("engine_unavailable", "not_started")
)

// chatgptModel reports a model the engine serves on a ChatGPT sign-in. The
// match is exact, as the engine's own (pkg/model/provider/openai/chatgpt.go),
// and connection validation admits only a lowercase provider part, so no
// other casing of chatgpt reaches the engine.
func chatgptModel(model string) bool { return strings.HasPrefix(model, "chatgpt/") }

func (c connection) chatgptDir() string { return filepath.Join(c.ConfigDir, chatgptFolder) }

// chatgptFolderInfo holds the reserved folder to the rules of a Claude CLI
// login folder: a real folder of this user, reached without a link, that no
// one else can write. A missing folder is not an error of its own.
func chatgptFolderInfo(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	real, problem := filepath.EvalSymlinks(path)
	if err != nil || problem != nil || real != filepath.Clean(path) || !info.IsDir() || info.Mode().Perm()&0022 != 0 || !mine(info) {
		return nil, errUnsafe
	}
	return info, nil
}

func mine(info fs.FileInfo) bool { return info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid()) }

// plain reports a regular file of this user with one link, the only kind
// of entry the engine's own names may be.
func plain(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink == 1 && mine(info)
}

// chatgptReady reads a chatgpt/ model's readiness from the sign-in file
// alone and never runs the engine: the doctor's credential lookup can
// refresh the token, and a check cut short could lose the new one. Ready
// means the file is there, not that the provider accepts it.
func (c connection) chatgptReady() error {
	dir := c.chatgptDir()
	if _, err := chatgptFolderInfo(dir); errors.Is(err, fs.ErrNotExist) {
		return errLogin
	} else if err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Join(dir, chatgptAuth))
	if err != nil || !plain(info) || info.Mode().Perm() != 0600 {
		return errLogin
	}
	return nil
}

// signin is the reserved folder opened for one engine start. It holds a
// shared lock on the folder that the engine inherits, so the lock lasts as
// long as the engine does, even when Manager ends first. A nil signin is an
// engine that serves no chatgpt/ model.
// Satisfies: S1.10.1.
type signin struct {
	path string
	dir  *os.File
}

func (s *signin) Close() {
	if s != nil {
		_ = s.dir.Close()
	}
}

// openSignin makes the account's reserved folder with mode 0700 when it is
// missing, checks it and scrubs it, and returns it holding the shared lock.
func (c connection) openSignin() (*signin, error) {
	if real, err := filepath.EvalSymlinks(c.ConfigDir); err != nil || real != filepath.Clean(c.ConfigDir) {
		return nil, errUnsafe
	}
	path := c.chatgptDir()
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, errUnsafe
	}
	info, err := chatgptFolderInfo(path)
	if err != nil {
		return nil, errUnsafe
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, errUnsafe
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, errUnsafe
	}
	if opened, err := dir.Stat(); err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, errUnsafe
	}
	if err := scrub(root, dir); err != nil {
		dir.Close()
		return nil, err
	}
	return &signin{path: path, dir: dir}, nil
}

// scrub leaves only the engine's own names in the reserved folder before an
// engine starts on it. Each engine holds a shared lock on the folder, so an
// exclusive lock got at once means no engine is live: then every other entry
// goes, by name inside the folder Manager opened, never through a link and
// never outside it. A live engine may be saving a refreshed sign-in through
// its temporary sibling, so then nothing goes and only that sibling is
// tolerated. Either way anything else left refuses the start with
// login_folder_unclean. It returns holding the shared lock.
func scrub(root *os.Root, dir *os.File) error {
	fd := int(dir.Fd())
	err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
		return errUnsafe
	}
	live := err != nil
	if !live {
		names, err := entries(root)
		if err != nil {
			return errUnclean
		}
		for _, name := range names {
			if info, err := root.Lstat(name); err != nil || !kept(name, info, false) {
				_ = root.RemoveAll(name)
			}
		}
		if !clean(root, false) {
			return errUnclean
		}
	}
	if syscall.Flock(fd, syscall.LOCK_SH) != nil {
		return errUnsafe
	}
	if live && !clean(root, true) {
		return errUnclean
	}
	return nil
}

func entries(root *os.Root) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Readdirnames(-1)
}

// clean reports whether the folder holds only kept entries. One gone since
// the listing, such as a temporary sibling just renamed, is no entry.
func clean(root *os.Root, live bool) bool {
	names, err := entries(root)
	if err != nil {
		return false
	}
	for _, name := range names {
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !kept(name, info, live) {
			return false
		}
	}
	return true
}

func kept(name string, info fs.FileInfo, live bool) bool {
	return plain(info) && (slices.Contains(chatgptKept, name) || live && chatgptRefresh.MatchString(name))
}

// SignIn signs a Docker Agent account of the project in to ChatGPT. It runs
// the engine's own setup, which needs a terminal and a browser, on the
// operator's terminal with the account's reserved folder as its config
// folder. Of the operator's environment env it passes on only TERM, LANG
// and the LC_ variables. It scrubs that folder before and after, as before
// an engine start. It returns nil only when the setup succeeds and the
// sign-in file is there. The account must be a Docker Agent account that a
// chatgpt/ provider names.
func SignIn(home, name string, env []string, in io.Reader, out, errOut io.Writer) error {
	file, err := readConnections(home)
	if err != nil {
		return err
	}
	login, ok := file.Accounts[name]
	if !ok {
		return errors.New("account_unknown")
	}
	served := false
	for _, c := range file.Connections {
		served = served || slices.ContainsFunc(c.Providers, func(p Provider) bool { return p.Account == name && chatgptModel(p.Model) })
	}
	c := connection{Driver: login.Driver, Executable: login.Executable, ConfigDir: login.ConfigDir}
	if info, err := os.Stat(c.ConfigDir); !served || c.Driver != "docker-agent" || !executable(c.Executable) ||
		!filepath.IsAbs(c.ConfigDir) || err != nil || !info.IsDir() {
		return errors.New("connection_invalid")
	}
	folder, err := c.openSignin()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "manager-signin-")
	if err != nil {
		folder.Close()
		return errSetup
	}
	defer os.RemoveAll(dir)
	// The terminal's own interrupt reaches the setup, and Manager scrubs
	// the folder after it ends either way.
	cmd := c.engine(context.Background(), dir, folder, "setup")
	cmd.Env = append(cmd.Env, terminalEnv(env)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut
	ran := cmd.Run()
	folder.Close()
	var exit *exec.ExitError
	if ran != nil && !errors.As(ran, &exit) {
		return errSetup
	}
	after, err := c.openSignin()
	if err != nil {
		return err
	}
	after.Close()
	// A failed setup fails the sign-in, even when an earlier file stays.
	if ran != nil {
		return errors.New("login_failed")
	}
	return c.chatgptReady()
}

// terminalEnv keeps of the operator's environment only what a setup on the
// terminal needs to draw and to open a browser: TERM, LANG and the LC_
// variables.
func terminalEnv(env []string) []string {
	var kept []string
	for _, v := range env {
		name, _, _ := strings.Cut(v, "=")
		if name == "TERM" || name == "LANG" || strings.HasPrefix(name, "LC_") {
			kept = append(kept, v)
		}
	}
	return kept
}
