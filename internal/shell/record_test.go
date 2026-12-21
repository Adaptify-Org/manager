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

	"manager/internal/testenv"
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
	// A copy that also names a terminal never runs, so it keeps no record.
	terminal := c
	terminal.Terminal = Terminal{Workspace: "app"}
	if !c.Recorded() || terminal.Recorded() || terminal.Binding() == "" {
		t.Fatal("a record for a copy that never runs")
	}
	for _, other := range []Record{
		c.Review(firstProcess).Record(firstProcess, started),
		Config{Persist: true, Executable: "/bin/sh"}.Bind(tmp, [32]byte{9}).Record(firstProcess, started),
		Config{Checkout: c.Checkout}.Record(firstProcess, started),
		terminal.Record(firstProcess, started),
		c.Record("../"+firstProcess[3:], started),
	} {
		if other.Kept() {
			t.Fatal("kept", other)
		}
		other.Start("main", "openai/gpt-5")
		other.End("succeeded", "", nil)
	}
	if _, err := os.Lstat(workspaces(tmp)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a record outside a development copy", err)
	}
	r := c.Record(firstProcess, started)
	if _, ok := r.Line(); ok || !r.Kept() {
		t.Fatal("a line before any record")
	}
	fake := "=== end 2026-12-15T09:00:00.000Z 2 bytes\n{}\n"
	r.Start("main", "openai/gpt-5")
	r.Request([]byte(`{"prompt":"look"}`))
	r.Command("printf fake")
	r.Result("exit=0\n"+fake, nil)
	r.Command("false")
	r.Result("", errors.New("Actor messaging unavailable"))
	r.Answer(json.RawMessage(`"done"`))
	r.End("succeeded", "", nil)
	r.Command("echo late")
	r.Result("exit=0\nlate\n", nil)
	r.Answer(json.RawMessage(`"late"`))
	path := filepath.Join(c.store+".record", "20261215T090000.123Z-"+firstProcess+".txt")
	want := []recorded{
		{"start", `{"process_id":"` + firstProcess + `","started":"2026-12-15T09:00:00.123456789Z","account":"main","model":"openai/gpt-5"}`},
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
	big.Start("main", "openai/gpt-5")
	chunk := strings.Repeat("y", 1<<20)
	for range 10 {
		big.Command("yes")
		big.Result(chunk, nil)
	}
	big.Answer(json.RawMessage(`"late"`))
	big.End("failed", "timeout", nil)
	path = filepath.Join(c.store+".record", "20261215T090001.123Z-"+secondProcess+".txt")
	got := entries(t, path)
	info, err := os.Lstat(path)
	n := len(got)
	if err != nil || info.Size() > recordRun || n != 19 || got[n-4].kind != "command" || got[n-3].kind != "result" ||
		!strings.HasPrefix(chunk, got[n-3].body) || len(got[n-3].body) == len(chunk) ||
		got[n-2] != (recorded{"cut", recordCut}) || got[n-1] != (recorded{"end", `{"status":"failed","error":"timeout"}`}) {
		t.Fatal(n, info, err)
	}
	if size := info.Size() - int64(len(got[n-1].body)+len(fmt.Sprintf("=== end 2026-12-15T09:00:00.000Z %d bytes\n\n", len(got[n-1].body)))); size <= recordRun-recordReserve {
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

// Past 1 GiB the oldest files go first, never the file of the Process that
// prunes, and nothing that is not a regular file. Prune counts what went.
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
		sized(t, filepath.Join(dir, name), recordLimit/32*9)
	}
	if os.Symlink(filepath.Join(dir, "e.txt"), filepath.Join(dir, "b0")) != nil || os.Mkdir(filepath.Join(dir, "b1"), 0700) != nil {
		t.Fatal("setup")
	}
	if removed := prune(dir, "a.txt"); removed != 2 {
		t.Fatal(removed)
	}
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

// The line names how many earlier runs Start removed, even when the folder
// was made by another Process after this one's record was set up.
// Verifies: F1.25.
func TestRecordPrunedLine(t *testing.T) {
	tmp, source := developmentSource(t)
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{13})
	started := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	r := c.Record(firstProcess, started)
	if _, ok := r.Line(); ok {
		t.Fatal("a line before any record")
	}
	other := c.Record(strings.Repeat("B", 26), started.Add(-time.Hour))
	other.Start("main", "openai/gpt-5")
	if other.removed != 0 {
		t.Fatal("pruned a folder within its bound")
	}
	for _, name := range []string{"20000101T000000.000Z-A.txt", "20000101T000001.000Z-A.txt"} {
		sized(t, filepath.Join(c.store+".record", name), recordLimit/2+1)
	}
	r.Start("main", "openai/gpt-5")
	line, ok := r.Line()
	if !ok || line != recordLine+" Manager removed the files of 1 earlier run, oldest first, to keep this record within 1 GiB." {
		t.Fatal(ok, line)
	}
}

// Manager writes a record only into a private folder of its own, never
// through a link or into a directory, and starts no file over one that is
// already there.
// Verifies: F1.25.
func TestRecordRefusals(t *testing.T) {
	tmp, source := developmentSource(t)
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{12})
	started := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	dir, elsewhere := c.store+".record", filepath.Join(tmp, "elsewhere")
	if os.MkdirAll(filepath.Dir(dir), 0700) != nil || os.Mkdir(elsewhere, 0700) != nil || os.Symlink(elsewhere, dir) != nil {
		t.Fatal("setup")
	}
	empty := func(dir string) {
		t.Helper()
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("wrote", dir, files, err)
		}
	}
	write := func(r Record) {
		r.Start("main", "openai/gpt-5")
		r.Request([]byte(`{"prompt":"look"}`))
		r.End("succeeded", "", nil)
	}
	// A link at the folder.
	write(c.Record(firstProcess, started))
	empty(elsewhere)
	// A folder another user could write to.
	if os.Remove(dir) != nil || os.Mkdir(dir, 0700) != nil || os.Chmod(dir, 0755) != nil {
		t.Fatal("setup")
	}
	write(c.Record(firstProcess, started))
	empty(dir)
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("setup")
	}
	r := c.Record(firstProcess, started)
	r.Start("main", "openai/gpt-5")
	if os.Chmod(dir, 0755) != nil {
		t.Fatal("setup")
	}
	r.Request([]byte(`{"prompt":"look"}`))
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("setup")
	}
	if got := entries(t, filepath.Join(dir, r.name)); len(got) != 1 || got[0].kind != "start" {
		t.Fatalf("%q", got)
	}
	// A link, a directory or a file at the file's name.
	target := filepath.Join(elsewhere, "target")
	linked, folder, existing := c.Record(secondProcess, started), c.Record("CCCCCCCCCCCCCCCCCCCCCCCCCC", started), c.Record("DDDDDDDDDDDDDDDDDDDDDDDDDD", started)
	if os.WriteFile(target, []byte("planted"), 0600) != nil || os.Symlink(target, filepath.Join(dir, linked.name)) != nil ||
		os.Mkdir(filepath.Join(dir, folder.name), 0700) != nil || os.WriteFile(filepath.Join(dir, existing.name), []byte("planted"), 0600) != nil {
		t.Fatal("setup")
	}
	write(linked)
	write(folder)
	existing.Start("main", "openai/gpt-5")
	empty(filepath.Join(dir, folder.name))
	for _, path := range []string{target, filepath.Join(dir, existing.name)} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "planted" {
			t.Fatal("wrote", path, string(data), err)
		}
	}
	if info, err := os.Lstat(filepath.Join(dir, linked.name)); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("replaced the link", info, err)
	}
}

// A session that takes a copy empties its folder of full output, apart
// from the files a session of the same Process left there, and numbers its
// own files after them. It removes a link, never what the link names.
// Verifies: F1.25.
func TestOutputClean(t *testing.T) {
	tmp := t.TempDir()
	dir, elsewhere := filepath.Join(tmp, "out"), filepath.Join(tmp, "elsewhere")
	if os.Mkdir(dir, 0700) != nil || os.Mkdir(elsewhere, 0700) != nil || os.WriteFile(filepath.Join(elsewhere, "target"), nil, 0600) != nil {
		t.Fatal("setup")
	}
	for _, name := range []string{firstProcess + "-2.txt", firstProcess + "-5.txt", firstProcess + "-05.txt", secondProcess + "-9.txt", "3.txt"} {
		sized(t, filepath.Join(dir, name), 1)
	}
	if os.Symlink(filepath.Join(elsewhere, "target"), filepath.Join(dir, firstProcess+"-7.txt")) != nil ||
		os.Mkdir(filepath.Join(dir, firstProcess+"-8.txt"), 0700) != nil {
		t.Fatal("setup")
	}
	s := Session{}
	s.Record(Record{process: firstProcess})
	s.clean(dir)
	files, err := os.ReadDir(dir)
	var names []string
	for _, file := range files {
		names = append(names, file.Name())
	}
	s.commands++
	if err != nil || !slices.Equal(names, []string{firstProcess + "-2.txt", firstProcess + "-5.txt"}) || s.outputName() != firstProcess+"-6.txt" {
		t.Fatal(names, err, s.outputName())
	}
	if os.Symlink(elsewhere, filepath.Join(tmp, "linked")) != nil {
		t.Fatal("setup")
	}
	s.clean(filepath.Join(tmp, "linked"))
	(&Session{}).clean(dir)
	for _, path := range []string{dir, filepath.Join(tmp, "linked")} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("kept", path, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(elsewhere, "target")); err != nil {
		t.Fatal("removed through a link", err)
	}
}

// The Actor reads the record of its own copy at $MANAGER_RECORD and can
// change nothing in it. Another instance's copy cannot read it. A run's
// start prunes the folder, and the record's line says how many runs went.
// Files of full output name the Process. A second session of the same
// Process keeps its earlier files.
// Verifies: F1.25.
func TestRecordSandbox(t *testing.T) {
	testenv.NeedSandbox(t)
	tmp, source := developmentSource(t)
	c := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{10})
	other := Config{Persist: true, Checkout: Checkout{Root: source, Branch: "main"}}.Bind(tmp, [32]byte{11})
	dir := c.store + ".record"
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"20000101T000000.000Z-1.txt", "20000101T000000.000Z-2.txt", "20000101T000000.000Z-3.txt", "20000101T000000.000Z-4.txt"} {
		sized(t, filepath.Join(dir, name), recordLimit/32*9)
	}
	r := c.Record(secondProcess, time.Now())
	r.Start("main", "openai/gpt-5")
	if line, ok := r.Line(); !ok || line != recordLine+" Manager removed the files of 1 earlier run, oldest first, to keep this record within 1 GiB." {
		t.Fatal(line, ok)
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
	if got := develop(&s, c, `test "$MANAGER_RECORD" = `+dir+` && ls "$MANAGER_RECORD" && grep -c '"account":"main"' "$MANAGER_RECORD"/`+own); got != "exit=0\n20000101T000000.000Z-2.txt\n20000101T000000.000Z-3.txt\n20000101T000000.000Z-4.txt\n"+own+"\n1\n" {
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
	s.Close()
	sized(t, c.store+".out/"+firstProcess+"-1.txt", 1)
	var again Session
	defer again.Close()
	again.Record(r)
	if got := develop(&again, c, "seq 1 100000; ls "+c.store+".out"); !strings.Contains(got, "[Full output: "+c.store+".out/"+secondProcess+"-4.txt, ") {
		t.Fatal(got[max(0, len(got)-300):])
	}
	if files, err := os.ReadDir(c.store + ".out"); err != nil || len(files) != 2 || files[0].Name() != secondProcess+"-3.txt" || files[1].Name() != secondProcess+"-4.txt" {
		t.Fatal(files, err)
	}
	var o Session
	defer o.Close()
	if got := develop(&o, other, `test "$MANAGER_RECORD" = `+other.store+`.record && ! ls `+dir+` 2>/dev/null && ! cat `+dir+"/"+own+` 2>/dev/null`); got != "exit=0\n" {
		t.Fatal(got)
	}
}
