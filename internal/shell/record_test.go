package shell

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const firstProcess, secondProcess = "AAAAAAAAAAAAAAAAAAAAAAAAAA", "BBBBBBBBBBBBBBBBBBBBBBBBBB"

type recorded struct{ kind, body string }

// entries reads a record as Manager wrote it: each header, a body of the
// size it states and a line break, to the end of the file.
func entries(t *testing.T, path string) []recorded {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []recorded
	for len(data) > 0 {
		line, rest, ok := bytes.Cut(data, []byte("\n"))
		var kind, at string
		var size int
		_, err := fmt.Sscanf(string(line), "=== %s %s %d bytes", &kind, &at, &size)
		if _, bad := time.Parse("2006-01-02T15:04:05.000Z", at); !ok || err != nil || bad != nil ||
			fmt.Sprintf("=== %s %s %d bytes", kind, at, size) != string(line) || len(rest) < size+1 || rest[size] != '\n' {
			t.Fatalf("damaged record at %q", line)
		}
		got = append(got, recorded{kind, string(rest[:size])})
		data = rest[size+1:]
	}
	return got
}

// developmentSource makes a repository for a development copy.
func developmentSource(t *testing.T) (tmp, source string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source = filepath.Join(tmp, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "fixture"}} {
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	return tmp, source
}

// sized makes a file of the given size without writing its bytes.
func sized(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

// Only a development copy keeps a record, one file per Process. Each entry
// is one header, its body and a line break, so output that looks like a
// header stays inside its body. After the end the file takes nothing more.
// Verifies: F1.25.
func TestRecord(t *testing.T) {
	tmp, source := developmentSource(t)
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{8})
	started := time.Date(2026, 12, 15, 9, 0, 0, 123456789, time.UTC)
	for _, other := range []Record{
		c.Review(firstProcess).Record(firstProcess, started),
		Config{Persist: true, Executable: "/bin/sh"}.Bind(tmp, [32]byte{9}).Record(firstProcess, started),
		Config{Checkout: c.Checkout}.Record(firstProcess, started),
		c.Record("../"+firstProcess[3:], started),
	} {
		other.Start("codex", "openai/gpt-5")
		other.End("succeeded", "")
	}
	if _, err := os.Lstat(workspaces(tmp)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a record outside a development copy", err)
	}
	r := c.Record(firstProcess, started)
	if _, ok := r.Line(); ok {
		t.Fatal("a line before any record")
	}
	fake := "=== end 2026-12-15T09:00:00.000Z 2 bytes\n{}\n"
	r.Start("codex", "openai/gpt-5")
	r.Request([]byte(`{"prompt":"look"}`))
	r.Shell("printf fake", "exit=0\n"+fake, nil)
	r.Shell("false", "", errors.New("Actor messaging unavailable"))
	r.Answer(json.RawMessage(`"done"`))
	r.End("succeeded", "")
	r.Shell("echo late", "exit=0\nlate\n", nil)
	r.Answer(json.RawMessage(`"late"`))
	path := filepath.Join(c.store+".record", "20261215T090000.123Z-"+firstProcess+".txt")
	want := []recorded{
		{"start", `{"process_id":"` + firstProcess + `","started":"2026-12-15T09:00:00.123456789Z","provider":"codex","model":"openai/gpt-5"}`},
		{"request", `{"prompt":"look"}`},
		{"command", "printf fake"}, {"result", "exit=0\n" + fake},
		{"command", "false"}, {"error", "Actor messaging unavailable"},
		{"answer", `"done"`},
		{"end", `{"status":"succeeded"}`},
	}
	if got := entries(t, path); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	file, err := os.Lstat(path)
	folder, err2 := os.Lstat(filepath.Dir(path))
	if err != nil || err2 != nil || file.Mode() != 0400 || folder.Mode() != os.ModeDir|0700 {
		t.Fatal(file, folder, err, err2)
	}
	if line, ok := c.Record(secondProcess, started.Add(time.Second)).Line(); !ok || line != recordLine {
		t.Fatal("no line with a record", line)
	}

	// At its bound a file says so once, after the entry it cut short, and
	// still takes the end.
	big := c.Record(secondProcess, started.Add(time.Second))
	big.Start("codex", "openai/gpt-5")
	chunk := strings.Repeat("y", 1<<20)
	for range 10 {
		big.Shell("yes", chunk, nil)
	}
	big.Answer(json.RawMessage(`"late"`))
	big.End("failed", "timeout")
	path = filepath.Join(c.store+".record", "20261215T090001.123Z-"+secondProcess+".txt")
	got := entries(t, path)
	info, err := os.Lstat(path)
	n := len(got)
	if err != nil || info.Size() > outputCap || n != 19 || got[n-4].kind != "command" || got[n-3].kind != "result" ||
		!strings.HasPrefix(chunk, got[n-3].body) || len(got[n-3].body) == len(chunk) ||
		got[n-2] != (recorded{"cut", recordCut}) || got[n-1] != (recorded{"end", `{"status":"failed","error":"timeout"}`}) {
		t.Fatal(n, info, err)
	}
	if size := info.Size() - int64(len(got[n-1].body)+len(fmt.Sprintf("=== end 2026-12-15T09:00:00.000Z %d bytes\n\n", len(got[n-1].body)))); size <= outputCap-recordReserve {
		t.Fatal("cut early", size)
	}
	s := Session{commands: 1}
	if s.outputName() != "1.txt" {
		t.Fatal(s.outputName())
	}
	s.Record(r)
	s.commands = 2
	if s.outputName() != firstProcess+"-2.txt" {
		t.Fatal(s.outputName())
	}
}

// Past 32 MiB the oldest files go first, never the file of the Process that
// prunes, and nothing that is not a regular file.
// Verifies: F1.25.
func TestRecordPrune(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt"} {
		sized(t, filepath.Join(dir, name), 9<<20)
	}
	if os.Symlink(filepath.Join(dir, "e.txt"), filepath.Join(dir, "b0")) != nil || os.Mkdir(filepath.Join(dir, "b1"), 0700) != nil {
		t.Fatal("setup")
	}
	prune(dir, "a.txt")
	files, err := os.ReadDir(dir)
	var names []string
	for _, file := range files {
		names = append(names, file.Name())
	}
	if err != nil || !slices.Equal(names, []string{"a.txt", "b0", "b1", "d.txt", "e.txt"}) {
		t.Fatal(names, err)
	}
	prune(filepath.Join(dir, "b0"), "")
	if _, err := os.Lstat(filepath.Join(dir, "e.txt")); err != nil {
		t.Fatal("pruned through a link")
	}
}

// The Actor reads the record of its own copy at $MANAGER_RECORD and can
// change nothing in it. Another instance's copy cannot read it. The copy's
// first command prunes the folder, and files of full output name the
// Process.
// Verifies: F1.25.
func TestRecordSandbox(t *testing.T) {
	tmp, source := developmentSource(t)
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{10})
	other := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{11})
	dir := c.store + ".record"
	r := c.Record(secondProcess, time.Now())
	r.Start("codex", "openai/gpt-5")
	for _, name := range []string{"20000101T000000.000Z-1.txt", "20000101T000000.000Z-2.txt", "20000101T000000.000Z-3.txt", "20000101T000000.000Z-4.txt"} {
		sized(t, filepath.Join(dir, name), 9<<20)
	}
	var s Session
	defer s.Close()
	s.Record(r)
	develop := func(s *Session, c Config, code string) string {
		t.Helper()
		got, err := s.develop(t.Context(), c, code)
		if err != nil {
			t.Fatal(code, err)
		}
		return got
	}
	own := r.name
	if got := develop(&s, c, `test "$MANAGER_RECORD" = `+dir+` && ls "$MANAGER_RECORD" && grep -c '"provider":"codex"' "$MANAGER_RECORD"/`+own); got != "exit=0\n20000101T000000.000Z-2.txt\n20000101T000000.000Z-3.txt\n20000101T000000.000Z-4.txt\n"+own+"\n1\n" {
		t.Fatal(got)
	}
	before, err := os.ReadFile(filepath.Join(dir, own))
	if err != nil {
		t.Fatal(err)
	}
	try := fmt.Sprintf(`out=%s; f=$out/%s
for try in "touch $out/new" "mkdir $out/dir" "echo x >>$f" ": >$f" "rm -f $f" "mv $f $out/moved" "mv $f moved" "ln -s $f $out/link" "ln $f $out/hard" "ln $f hard" "cp $f $out/copy" "chmod 0644 $f" "touch $f" "rm -rf $out" "mv $out ../moved"; do
	if (eval "$try") 2>/dev/null; then echo "allowed: $try"; fi
done
ls $out | wc -l | tr -d ' '`, dir, own)
	if got := develop(&s, c, try); got != "exit=0\n4\n" {
		t.Fatal(got)
	}
	if after, err := os.ReadFile(filepath.Join(dir, own)); err != nil || !bytes.Equal(before, after) {
		t.Fatal("the command changed the record")
	}
	if got := develop(&s, c, "seq 1 100000"); !strings.Contains(got, "[Full output: "+c.store+".out/"+secondProcess+"-3.txt, ") {
		t.Fatal(got[max(0, len(got)-300):])
	}
	var o Session
	defer o.Close()
	if got := develop(&o, other, `test "$MANAGER_RECORD" = `+other.store+`.record && ! ls `+dir+` 2>/dev/null && ! cat `+dir+"/"+own+` 2>/dev/null`); got != "exit=0\n" {
		t.Fatal(got)
	}
}
