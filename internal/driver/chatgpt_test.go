package driver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// chatgptAccount is a Docker Agent login folder of two accounts, main for
// an openai key and plus for a ChatGPT sign-in. Its stand-in engine notes its environment, arguments and
// working folder in the login folder. Asked to hold, it leaves a process
// behind that keeps the files it inherited, as an engine's tool server
// would. Its doctor finds the key provider's key unless told there is none.
// Its setup signs in and also writes a settings file, an env file and a
// hook, as the engine's other setup paths would, or fails after writing the
// settings file.
func chatgptAccount(t *testing.T) connection {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	login, exe := filepath.Join(dir, "login"), filepath.Join(dir, "docker-agent")
	if err := os.Mkdir(login, 0700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
env >"$DOCKER_AGENT_DATA_DIR/environment"
printf '%s\n' "$@" >"$DOCKER_AGENT_DATA_DIR/args"
pwd >"$DOCKER_AGENT_DATA_DIR/pwd"
if [ -e "$DOCKER_AGENT_DATA_DIR/hold" ]; then
	# Job control puts the holder in a group of its own, as a process that
	# left the engine's group, which the end of the run does not reach.
	set -m
	sleep 30 </dev/null >/dev/null 2>&1 &
	echo $! >"$DOCKER_AGENT_DATA_DIR/held"
	set +m
fi
if [ "$1" = doctor ]; then
	for team; do :; done
	found=true
	[ -e "$DOCKER_AGENT_DATA_DIR/nokey" ] && found=false
	echo '{"agent_file":{"ref":"'"$team"'","requirements":[{"env_var":"OPENAI_API_KEY","found":'$found'}]}}'
	exit 0
fi
if [ "$1" = setup ]; then
	[ -e "$DOCKER_AGENT_DATA_DIR/cancel" ] && exit 0
	cd "$DOCKER_AGENT_CONFIG_DIR" || exit 2
	umask 077
	if [ -e "$DOCKER_AGENT_DATA_DIR/fail" ]; then
		echo 'settings: {}' >config.yaml
		exit 3
	fi
	echo '{}' >chatgpt-auth.json
	echo 'settings: {}' >config.yaml
	echo 'PROVIDER_KEY=fixture' >.env
	mkdir hooks.d && echo '{}' >hooks.d/hook.yaml
	echo signed in
	exit 0
fi
exit 1
`
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return connection{Accounts: []string{"main", "plus"}, logins: map[string]account{
		"main": {Provider: "openai", Driver: "docker-agent", Executable: exe, ConfigDir: login},
		"plus": {Provider: "chatgpt", Driver: "docker-agent", Executable: exe, ConfigDir: login},
	}}.on("main", "openai/gpt-5")
}

// oneShot runs a one-shot task on the model and returns what the engine
// noted of its environment, empty when it did not start.
func oneShot(t *testing.T, c connection, model string) (string, error) {
	t.Helper()
	lease, err := os.CreateTemp(t.TempDir(), "lease")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	noted := filepath.Join(c.ConfigDir, "environment")
	_ = os.Remove(noted)
	account, err := c.serve(model, "")
	if err != nil {
		t.Fatal(err)
	}
	task := &Task{profile: c, Account: account, model: model, Usage: &Usage{}}
	_, err = task.runAgent(t.Context(), lease, []byte(`{}`), nil)
	env, _ := os.ReadFile(noted)
	return string(env), err
}

// holder returns what ends the process the stand-in left holding its
// files, which also ends at the end of the test.
func holder(t *testing.T, c connection) func() {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.ConfigDir, "held"))
	pid, problem := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || problem != nil {
		t.Fatal(err, problem)
	}
	end := func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
	}
	t.Cleanup(end)
	return end
}

func plant(t *testing.T, files map[string]string) {
	t.Helper()
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func listing(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// A ChatGPT account's engine gets the account's reserved folder as its
// config folder, made with mode 0700, for a one-shot run and for an Agent
// kept online. Another account's engine never gets it, and its run makes
// no folder.
// Verifies: S1.10.1.
func TestChatGPTConfigFolder(t *testing.T) {
	c := chatgptAccount(t)
	reserved := "DOCKER_AGENT_CONFIG_DIR=" + filepath.Join(c.ConfigDir, "chatgpt") + "\n"
	env, err := oneShot(t, c, "openai/gpt-5")
	if env == "" || strings.Contains(env, "DOCKER_AGENT_CONFIG_DIR") || fmt.Sprint(err) != "driver_failed" {
		t.Fatal("another account got the reserved folder", err)
	}
	if _, err := os.Lstat(filepath.Join(c.ConfigDir, "chatgpt")); !os.IsNotExist(err) {
		t.Fatal("another account made the reserved folder", err)
	}
	env, err = oneShot(t, c, "chatgpt/gpt-5")
	if !strings.Contains(env, reserved) || fmt.Sprint(err) != "driver_failed" {
		t.Fatal("a ChatGPT account ran without its folder", err)
	}
	if info, err := os.Lstat(filepath.Join(c.ConfigDir, "chatgpt")); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatal("the reserved folder", info, err)
	}

	// An Agent kept online serves the Actor's own model on its one account,
	// so it gets the folder when that account is a ChatGPT sign-in.
	home := t.TempDir()
	body := fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  plus: {provider: chatgpt, driver: docker-agent, executable: %[1]q, config_dir: %[2]q}
connections:
  signin: {actor: builder, identity: team, role: builder, accounts: [plus]}
  plain: {actor: builder, identity: team, role: builder, accounts: [main]}
`, c.Executable, c.ConfigDir)
	if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"signin": true, "plain": false} {
		_ = os.Remove(filepath.Join(c.ConfigDir, "environment"))
		a := builder(name)
		if want {
			a.Agent.Model = "chatgpt/gpt-5"
		}
		if _, err := Launch(t.Context(), home, "builder", a, MCP{}); fmt.Sprint(err) != "agent_unavailable" {
			t.Fatal(name, err)
		}
		env, err := os.ReadFile(filepath.Join(c.ConfigDir, "environment"))
		if err != nil || strings.Contains(string(env), reserved) != want || !want && strings.Contains(string(env), "DOCKER_AGENT_CONFIG_DIR") {
			t.Fatal("online Agent", name, err)
		}
	}
}

// Before a start with no engine live on the folder, Manager removes every
// entry but the engine's own files, a link without following it, and the
// engine then starts.
// Verifies: S1.10.1.
func TestChatGPTScrub(t *testing.T) {
	c := chatgptAccount(t)
	folder, outside := filepath.Join(c.ConfigDir, "chatgpt"), t.TempDir()
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	plant(t, map[string]string{
		filepath.Join(folder, "chatgpt-auth.json"):       "{}",
		filepath.Join(folder, ".cagent_first_run"):       "",
		filepath.Join(folder, "config.yaml"):             "settings: {}",
		filepath.Join(folder, ".env"):                    "PROVIDER_KEY=fixture",
		filepath.Join(folder, "hooks.d", "hook.yaml"):    "{}",
		filepath.Join(folder, "unknown"):                 "",
		filepath.Join(folder, "chatgpt-auth.json123456"): "{}",
		filepath.Join(outside, "target"):                 "kept",
		filepath.Join(outside, "hooks", "hook.yaml"):     "kept",
	})
	for name, target := range map[string]string{"aliases.yaml": "target", "user-uuid": "target", "linked.d": "hooks"} {
		if err := os.Symlink(filepath.Join(outside, target), filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	env, err := oneShot(t, c, "chatgpt/gpt-5")
	if env == "" || fmt.Sprint(err) != "driver_failed" {
		t.Fatal("the engine did not start after the scrub", err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{".cagent_first_run", "chatgpt-auth.json"}) {
		t.Fatal(got)
	}
	for _, path := range []string{filepath.Join(outside, "target"), filepath.Join(outside, "hooks", "hook.yaml")} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "kept" {
			t.Fatal("removal followed a link", path, err)
		}
	}

	// Only the engine's exact names stay: another casing of a file the
	// engine loads goes too.
	plant(t, map[string]string{
		filepath.Join(folder, "Config.yaml"):          "settings: {}",
		filepath.Join(folder, "HOOKS.D", "hook.yaml"): "{}",
		filepath.Join(folder, ".ENV"):                 "PROVIDER_KEY=fixture",
	})
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env == "" || fmt.Sprint(err) != "driver_failed" {
		t.Fatal("the engine did not start after the scrub", err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{".cagent_first_run", "chatgpt-auth.json"}) {
		t.Fatal("another casing stayed", got)
	}
}

// With no engine live, an entry Manager cannot remove refuses the start with
// login_folder_unclean, and the engine does not start.
// Verifies: S1.10.1.
func TestChatGPTUnremovable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes any entry")
	}
	c := chatgptAccount(t)
	stuck := filepath.Join(c.ConfigDir, "chatgpt", "stuck")
	plant(t, map[string]string{filepath.Join(stuck, "file"): ""})
	if err := os.Chmod(stuck, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0700) })
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env != "" || fmt.Sprint(err) != "login_folder_unclean" {
		t.Fatal("an entry left behind did not refuse the start", err)
	}
}

// With an engine live on the folder, even after Manager closed its own copy,
// a start removes nothing: it tolerates the engine's temporary sibling of
// the sign-in and refuses with login_folder_unclean for anything else. Once
// that engine has ended, the next start removes the sibling.
// Verifies: S1.10.1.
func TestChatGPTLiveEngine(t *testing.T) {
	c := chatgptAccount(t)
	folder := filepath.Join(c.ConfigDir, "chatgpt")
	hold := filepath.Join(c.ConfigDir, "hold")
	plant(t, map[string]string{hold: ""})
	if _, err := oneShot(t, c, "chatgpt/gpt-5"); fmt.Sprint(err) != "driver_failed" {
		t.Fatal(err)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	end := holder(t, c)

	sibling := filepath.Join(folder, "chatgpt-auth.json4294967295")
	plant(t, map[string]string{sibling: "{}", filepath.Join(folder, "config.yaml"): "settings: {}"})
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env != "" || fmt.Sprint(err) != "login_folder_unclean" {
		t.Fatal("a stray did not refuse the start", err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{"chatgpt-auth.json4294967295", "config.yaml"}) {
		t.Fatal("a start removed files beside a live engine", got)
	}
	if err := os.Remove(filepath.Join(folder, "config.yaml")); err != nil {
		t.Fatal(err)
	}
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env == "" || fmt.Sprint(err) != "driver_failed" {
		t.Fatal("the temporary sibling refused the start", err)
	}
	if _, err := os.Lstat(sibling); err != nil {
		t.Fatal("a start removed the sibling beside a live engine", err)
	}

	end()
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env == "" || fmt.Sprint(err) != "driver_failed" {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sibling); !os.IsNotExist(err) {
		t.Fatal("a stale sibling stayed", err)
	}
}

// A link planted as the reserved folder or as the login folder is never
// followed, nor is a folder that others can write used, and the engine does
// not start.
// Verifies: S1.10.1.
func TestChatGPTUnsafeFolder(t *testing.T) {
	c := chatgptAccount(t)
	folder, outside := filepath.Join(c.ConfigDir, "chatgpt"), t.TempDir()
	plant(t, map[string]string{filepath.Join(outside, "config.yaml"): "kept"})
	if err := os.Symlink(outside, folder); err != nil {
		t.Fatal(err)
	}
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env != "" || fmt.Sprint(err) != "connection_unsafe" {
		t.Fatal("a linked folder was used", err)
	}
	if got := listing(t, outside); !slices.Equal(got, []string{"config.yaml"}) {
		t.Fatal("a link was followed", got)
	}
	if err := c.chatgptReady(); !errors.Is(err, errUnsafe) {
		t.Fatal(err)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []os.FileMode{0777, 0720, 0702} {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(folder, mode); err != nil {
			t.Fatal(err)
		}
		if env, err := oneShot(t, c, "chatgpt/gpt-5"); env != "" || fmt.Sprint(err) != "connection_unsafe" {
			t.Fatal("a folder others can write was used", mode, err)
		}
		if err := os.Remove(folder); err != nil {
			t.Fatal(err)
		}
	}

	// A login folder reached through a link gets no reserved folder.
	linked := filepath.Join(outside, "login")
	if err := os.Symlink(c.ConfigDir, linked); err != nil {
		t.Fatal(err)
	}
	c.logins["plus"] = account{Provider: "chatgpt", Driver: "docker-agent", Executable: c.Executable, ConfigDir: linked}
	if env, err := oneShot(t, c, "chatgpt/gpt-5"); env != "" || fmt.Sprint(err) != "connection_unsafe" {
		t.Fatal("a linked login folder was used", err)
	}
	if _, err := os.Lstat(folder); !os.IsNotExist(err) {
		t.Fatal("the folder was made through a link", err)
	}
}

// A ChatGPT account reads ready only from a sign-in file that is a regular
// file of this user with one link and mode 0600, in a safe reserved folder.
// The engine never runs for the check.
// Verifies: S1.10.1, F2.14.
func TestChatGPTReadiness(t *testing.T) {
	c := chatgptAccount(t).on("plus", "")
	folder, outside := filepath.Join(c.ConfigDir, "chatgpt"), t.TempDir()
	file := filepath.Join(folder, "chatgpt-auth.json")
	check := func() string {
		t.Helper()
		if err := c.ready(t.Context()); err != nil {
			return err.Error()
		}
		return "ready"
	}
	if got := check(); got != "login_required" {
		t.Fatal("no folder", got)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	plant(t, map[string]string{filepath.Join(outside, "auth.json"): "{}"})
	for name, set := range map[string]func() error{
		"no file":    func() error { return nil },
		"wrong mode": func() error { return os.WriteFile(file, []byte("{}"), 0644) },
		"link":       func() error { return os.Symlink(filepath.Join(outside, "auth.json"), file) },
		"hard link":  func() error { return os.Link(filepath.Join(outside, "auth.json"), file) },
		"folder":     func() error { return os.Mkdir(file, 0700) },
	} {
		_ = os.RemoveAll(file)
		if err := set(); err != nil {
			t.Fatal(err)
		}
		if got := check(); got != "login_required" {
			t.Fatal(name, got)
		}
	}
	_ = os.RemoveAll(file)
	plant(t, map[string]string{file: "{}"})
	if got := check(); got != "ready" {
		t.Fatal("a good file", got)
	}
	if err := os.Chmod(folder, 0777); err != nil {
		t.Fatal(err)
	}
	if got := check(); got != "connection_unsafe" {
		t.Fatal("a folder others can write", got)
	}
	if _, err := os.Stat(filepath.Join(c.ConfigDir, "environment")); !os.IsNotExist(err) {
		t.Fatal("the check ran the engine", err)
	}
}

// A key account and a ChatGPT account on one login folder are each checked
// on their own login. The Actor's check is the account of its own model,
// so a missing sign-in on the other account leaves it ready, and the
// connection check, of every account, names the account that fails.
// Verifies: S1.10.1, F2.14.
func TestChatGPTSharedFolder(t *testing.T) {
	c := chatgptAccount(t)
	home := t.TempDir()
	body := fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  plus: {provider: chatgpt, driver: docker-agent, executable: %[1]q, config_dir: %[2]q}
connections:
  mixed: {actor: builder, identity: team, role: builder, accounts: [main, plus]}
`, c.Executable, c.ConfigDir)
	if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	// check answers for the Actor, for main and for plus alone, then for
	// the connection.
	check := func() []string {
		t.Helper()
		var got []string
		for _, account := range []string{"", "main", "plus"} {
			_, err := Probe(t.Context(), home, "builder", builder("mixed"), account)
			got = append(got, fmt.Sprint(err)+CauseOf(err).Text())
		}
		err := Check(t.Context(), home, "builder", builder("mixed"))
		return append(got, fmt.Sprint(err)+CauseOf(err).Text())
	}
	out := "login_required cause=signed_out account="
	if got := check(); !slices.Equal(got, []string{"<nil>", "<nil>", out + "plus", out + "plus"}) {
		t.Fatal("signed out", got)
	}
	plant(t, map[string]string{filepath.Join(c.ConfigDir, "chatgpt", "chatgpt-auth.json"): "{}"})
	if got := check(); !slices.Equal(got, []string{"<nil>", "<nil>", "<nil>", "<nil>"}) {
		t.Fatal("signed in", got)
	}
	plant(t, map[string]string{filepath.Join(c.ConfigDir, "nokey"): ""})
	if got := check(); !slices.Equal(got, []string{out + "main", out + "main", "<nil>", out + "main"}) {
		t.Fatal("no key", got)
	}
}

// Connection validation admits only a lowercase provider, so an account
// that names chatgpt in another casing, which the engine would not serve on
// the sign-in, is refused when the connection is read: no check or sign-in
// runs the engine for it.
// Verifies: S1.10.1.
func TestChatGPTProviderCase(t *testing.T) {
	c := chatgptAccount(t)
	for _, provider := range []string{"ChatGPT", "CHATGPT"} {
		home := t.TempDir()
		body := fmt.Sprintf(`version: 3
accounts:
  main: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  plus: {provider: %s, driver: docker-agent, executable: %[1]q, config_dir: %[2]q}
connections:
  one: {actor: builder, identity: team, role: builder, accounts: [main, plus]}
`, c.Executable, c.ConfigDir, provider)
		if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Probe(t.Context(), home, "builder", builder("one"), ""); fmt.Sprint(err) != "connection_invalid" {
			t.Fatal(provider, err)
		}
		if err := SignIn(home, "plus", nil, strings.NewReader(""), io.Discard, io.Discard); fmt.Sprint(err) != "connection_invalid" {
			t.Fatal(provider, err)
		}
	}
	if _, err := os.Stat(filepath.Join(c.ConfigDir, "environment")); !os.IsNotExist(err) {
		t.Fatal("the engine ran", err)
	}
}

// The sign-in runs the engine's own setup in a temporary home with the
// reserved folder as its config folder and only the terminal's settings of
// the operator's environment, then leaves only the sign-in there. It refuses
// an unknown account, one whose provider is not chatgpt and one whose
// engine is not an absolute path. A setup that ends without a sign-in reads
// login_required, and one that fails reads login_failed and keeps an
// earlier sign-in. A process the setup leaves holding the folder makes the
// sign-in refuse with login_folder_unclean, removing nothing, until it ends.
// Verifies: S1.10.1.
func TestSignIn(t *testing.T) {
	c := chatgptAccount(t)
	home := t.TempDir()
	body := fmt.Sprintf(`version: 3
accounts:
  main: {provider: chatgpt, driver: docker-agent, executable: %q, config_dir: %q}
  other: {provider: openai, driver: docker-agent, executable: %q, config_dir: %q}
  relative: {provider: chatgpt, driver: docker-agent, executable: docker-agent, config_dir: %q}
connections:
  one: {actor: builder, identity: team, role: builder, accounts: [other, main]}
  two: {actor: builder, identity: team, role: builder, accounts: [relative]}
`, c.Executable, c.ConfigDir, c.Executable, t.TempDir(), t.TempDir())
	if err := os.WriteFile(filepath.Join(home, "connections.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	operator := []string{"TERM=xterm-256color", "LANG=en_US.UTF-8", "LC_ALL=C", "LC_CTYPE=UTF-8",
		"OPENAI_API_KEY=not-a-key", "PATH=/elsewhere", "HOME=/elsewhere", "DOCKER_AGENT_CONFIG_DIR=/elsewhere"}
	signIn := func(name string) (string, error) {
		var out bytes.Buffer
		err := SignIn(home, name, operator, strings.NewReader(""), &out, &out)
		return out.String(), err
	}
	for name, want := range map[string]string{"missing": "account_unknown", "other": "connection_invalid", "relative": "connection_invalid"} {
		if _, err := signIn(name); fmt.Sprint(err) != want {
			t.Fatal(name, err)
		}
	}
	plant(t, map[string]string{filepath.Join(c.ConfigDir, "cancel"): ""})
	if _, err := signIn("main"); !errors.Is(err, errLogin) {
		t.Fatal("a cancelled setup", err)
	}
	if err := os.Remove(filepath.Join(c.ConfigDir, "cancel")); err != nil {
		t.Fatal(err)
	}
	out, err := signIn("main")
	folder := filepath.Join(c.ConfigDir, "chatgpt")
	if err != nil || !strings.Contains(out, "signed in") {
		t.Fatal(out, err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{"chatgpt-auth.json"}) {
		t.Fatal("the sign-in left", got)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(c.ConfigDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if read("args") != "setup\n" || !strings.Contains(read("environment"), "DOCKER_AGENT_CONFIG_DIR="+folder+"\n") ||
		!strings.Contains(read("environment"), "DOCKER_AGENT_DATA_DIR="+c.ConfigDir+"\n") {
		t.Fatal("the setup ran unlike an engine of the account")
	}
	env := "\n" + read("environment")
	for _, v := range []string{"TERM=xterm-256color", "LANG=en_US.UTF-8", "LC_ALL=C", "LC_CTYPE=UTF-8", "PATH=/usr/bin:/bin"} {
		if !strings.Contains(env, "\n"+v+"\n") {
			t.Fatal("the setup missed", v)
		}
	}
	if strings.Contains(env, "OPENAI_API_KEY") || strings.Contains(env, "/elsewhere") {
		t.Fatal("the setup got more of the operator's environment")
	}
	if _, err := os.Stat(strings.TrimSpace(read("pwd"))); !os.IsNotExist(err) {
		t.Fatal("the setup's home stayed", err)
	}

	// A failed setup keeps the earlier sign-in and still cleans the folder.
	plant(t, map[string]string{filepath.Join(c.ConfigDir, "fail"): ""})
	if _, err := signIn("main"); fmt.Sprint(err) != "login_failed" {
		t.Fatal("a failed setup", err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{"chatgpt-auth.json"}) {
		t.Fatal("a failed setup left", got)
	}
	if err := os.Remove(filepath.Join(c.ConfigDir, "fail")); err != nil {
		t.Fatal(err)
	}

	// A process the setup leaves behind keeps the folder live.
	hold := filepath.Join(c.ConfigDir, "hold")
	plant(t, map[string]string{hold: ""})
	if _, err := signIn("main"); fmt.Sprint(err) != "login_folder_unclean" {
		t.Fatal("a held folder", err)
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	end := holder(t, c)
	if got := listing(t, folder); !slices.Equal(got, []string{".env", "chatgpt-auth.json", "config.yaml", "hooks.d"}) {
		t.Fatal("the sign-in removed files beside a live process", got)
	}
	end()
	if _, err := signIn("main"); err != nil {
		t.Fatal(err)
	}
	if got := listing(t, folder); !slices.Equal(got, []string{"chatgpt-auth.json"}) {
		t.Fatal("the sign-in left", got)
	}
}
