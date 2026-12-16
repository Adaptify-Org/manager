package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"manager/internal/driver"
	"manager/runtime"
)

const aguiProcess = "AAAAAAAAAAAAAAAAAAAAAAAAAA"

var aguiStart = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

type recorded struct {
	kind string
	at   time.Duration
	body string
}

// recordFile writes record entries as Manager's record does: a header
// with kind, time and size, then the body, under home's record folder.
func recordFile(t *testing.T, home string, entries ...recorded) string {
	t.Helper()
	dir := filepath.Join(home, "workspaces", "fixture.record")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, aguiStart.Format("20060102T150405.000Z")+"-"+aguiProcess+".txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, e := range entries {
		fmt.Fprintf(f, "=== %s %s %d bytes\n%s\n", e.kind, aguiStart.Add(e.at).Format("2006-01-02T15:04:05.000Z"), len(e.body), e.body)
	}
	return path
}

func aguiHome(t *testing.T) string {
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	return home
}

func process(status string, end time.Duration) *runtime.Process {
	p := &runtime.Process{ID: aguiProcess, Actor: "coder", RequestID: "req-1", InstanceID: "inst-1", Started: aguiStart, Status: status}
	if end != 0 {
		ended := aguiStart.Add(end)
		p.Ended = &ended
	}
	return p
}

// follow runs the stream over a sequence of polls: each poll returns the
// next Process and may first add entries to the record. It returns the
// lines written.
func follow(t *testing.T, home string, commands bool, polls ...func() *runtime.Process) []string {
	t.Helper()
	found := make([]func() ([]aguiFound, error), len(polls))
	for i, poll := range polls {
		found[i] = func() ([]aguiFound, error) {
			if p := poll(); p != nil {
				return []aguiFound{{p, "app-team", home}}, nil
			}
			return nil, nil
		}
	}
	lines, err := followFound(t, commands, found...)
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

// followFound runs the stream over polls that return what find returns,
// and returns the lines written and the error the stream ended with.
func followFound(t *testing.T, commands bool, polls ...func() ([]aguiFound, error)) ([]string, error) {
	t.Helper()
	var lines []string
	n := 0
	find := func() ([]aguiFound, error) {
		i := min(n, len(polls)-1)
		n++
		return polls[i]()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := followAGUI(ctx, find, commands, func(e aguiEvent) error {
		line, err := json.Marshal(e)
		lines = append(lines, string(line))
		return err
	}, time.Millisecond)
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	return lines, err
}

func fixed(p *runtime.Process) func() *runtime.Process { return func() *runtime.Process { return p } }

var aguiRunEntries = []recorded{
	{"start", 0, `{"process_id":"` + aguiProcess + `"}`},
	{"request", 0, `{"prompt":"secret prompt"}`},
	{"command", time.Second, "go test ./..."},
	{"result", 3 * time.Second, "exit=0\nok  \tmanager\n"},
	{"send", 4 * time.Second, `{"actor":"reviewer","thread":"t1"}`},
	{"reply", 6 * time.Second, `{"actor":"reviewer","thread":"t1","status":"succeeded","ms":2000,"process":"BBBBBBBBBBBBBBBBBBBBBBBBBB"}`},
	{"command", 7 * time.Second, "false"},
	{"result", 7*time.Second + 200*time.Millisecond, "exit=1\n"},
	{"answer", 8 * time.Second, `"secret answer"`},
	{"end", 8 * time.Second, `{"status":"succeeded"}`},
}

// A run with two shell commands and a send gives its events in the
// record's order, ARGS only with --commands, and no output text.
// Verifies: S2.6.1.
func TestAGUIRun(t *testing.T) {
	home := aguiHome(t)
	recordFile(t, home, aguiRunEntries...)
	got := follow(t, home, true, fixed(process("succeeded", 8*time.Second)))
	want := []string{
		`{"type":"RUN_STARTED","timestamp":1797411600000,"threadId":"inst-1","runId":"req-1","metadata":{"actor":"coder","process":"AAAAAAAAAAAAAAAAAAAAAAAAAA","project":"app-team"}}`,
		`{"type":"TOOL_CALL_START","timestamp":1797411601000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-1","toolCallName":"manager.shell"}`,
		`{"type":"TOOL_CALL_ARGS","timestamp":1797411601000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-1","delta":"{\"command\":\"go test ./...\"}"}`,
		`{"type":"TOOL_CALL_END","timestamp":1797411601000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-1"}`,
		`{"type":"TOOL_CALL_RESULT","timestamp":1797411603000,"messageId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-1-result","toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-1","content":"{\"exit\":0,\"duration_ms\":2000,\"output_bytes\":13}","role":"tool"}`,
		`{"type":"TOOL_CALL_START","timestamp":1797411604000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-2","toolCallName":"manager.send"}`,
		`{"type":"TOOL_CALL_ARGS","timestamp":1797411604000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-2","delta":"{\"actor\":\"reviewer\",\"thread\":\"t1\"}"}`,
		`{"type":"TOOL_CALL_END","timestamp":1797411604000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-2"}`,
		`{"type":"TOOL_CALL_RESULT","timestamp":1797411606000,"messageId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-2-result","toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-2","content":"{\"status\":\"succeeded\",\"duration_ms\":2000,\"process\":\"BBBBBBBBBBBBBBBBBBBBBBBBBB\"}","role":"tool"}`,
		`{"type":"TOOL_CALL_START","timestamp":1797411607000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-3","toolCallName":"manager.shell"}`,
		`{"type":"TOOL_CALL_ARGS","timestamp":1797411607000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-3","delta":"{\"command\":\"false\"}"}`,
		`{"type":"TOOL_CALL_END","timestamp":1797411607000,"toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-3"}`,
		`{"type":"TOOL_CALL_RESULT","timestamp":1797411607200,"messageId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-3-result","toolCallId":"AAAAAAAAAAAAAAAAAAAAAAAAAA-3","content":"{\"exit\":1,\"duration_ms\":200,\"output_bytes\":0}","role":"tool"}`,
		`{"type":"RUN_FINISHED","timestamp":1797411608000,"threadId":"inst-1","runId":"req-1","outcome":{"type":"success"},"metadata":{"status":"succeeded"}}`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
	without := follow(t, home, false, fixed(process("succeeded", 8*time.Second)))
	if !slices.Equal(without, slices.DeleteFunc(slices.Clone(want), func(line string) bool { return strings.Contains(line, "TOOL_CALL_ARGS") })) {
		t.Fatalf("without commands\n%s", strings.Join(without, "\n"))
	}
	for _, line := range append(got, without...) {
		if strings.Contains(line, "secret") || strings.Contains(line, "manager\\n") {
			t.Fatal("text of the run in", line)
		}
	}
}

// A command past 400 bytes is cut at a character boundary and marked; a
// call that failed has no exit status.
// Verifies: S2.6.1.
func TestAGUICommandCut(t *testing.T) {
	home := aguiHome(t)
	long := strings.Repeat("語", 200) // 600 bytes, 3 per character
	recordFile(t, home, recorded{"command", time.Second, long}, recorded{"error", 2 * time.Second, "isolated shell stopped"}, recorded{"end", 3 * time.Second, `{}`})
	got := follow(t, home, true, fixed(process("succeeded", 3*time.Second)))
	var args struct {
		Delta    string
		Metadata map[string]any
	}
	var delta struct{ Command string }
	if len(got) != 6 || json.Unmarshal([]byte(got[2]), &args) != nil || json.Unmarshal([]byte(args.Delta), &delta) != nil ||
		delta.Command != strings.Repeat("語", 133) || args.Metadata["truncated"] != true ||
		!strings.Contains(got[4], `"content":"{\"exit\":null,\"duration_ms\":1000,\"output_bytes\":0}"`) {
		t.Fatalf("%d %q %v\n%s", len(delta.Command), delta.Command, args.Metadata, strings.Join(got, "\n"))
	}
}

// Invalid UTF-8 before, at and after the 400-byte boundary, or in every
// other byte, decodes from TOOL_CALL_ARGS as at most 400 bytes of valid
// UTF-8, each run of invalid bytes one U+FFFD; so does a send's actor.
// Verifies: S2.6.1.
func TestAGUIInvalidUTF8(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		command, shown string
		truncated      bool
	}{
		{"\xff" + a(399), "�" + a(397), true},
		{a(397) + "\xff", a(397) + "�", false},
		{a(398) + "\xff", a(398), true},
		{a(399) + "\xff\xfe" + a(10), a(399), true},
		{a(400) + "\xff", a(400), true},
		{strings.Repeat("\xffa", 200), strings.Repeat("�a", 100), true},
		{strings.Repeat("\xff", 400), "�", false},
	}
	home := aguiHome(t)
	var entries []recorded
	for i, c := range cases {
		entries = append(entries, recorded{"command", time.Duration(i) * time.Second, c.command}, recorded{"result", time.Duration(i) * time.Second, "exit=0\n"})
	}
	entries = append(entries, recorded{"send", 10 * time.Second, "{\"actor\":\"re\xffviewer\",\"thread\":\"t\xc0\"}"}, recorded{"end", 11 * time.Second, `{}`})
	recordFile(t, home, entries...)
	got := follow(t, home, true, fixed(process("succeeded", 11*time.Second)))
	var shown []string
	for _, line := range got {
		var e struct {
			Type, Delta string
			Metadata    map[string]any
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "TOOL_CALL_ARGS" {
			continue
		}
		var args struct{ Command, Actor, Thread string }
		if json.Unmarshal([]byte(e.Delta), &args) != nil {
			t.Fatal(line)
		}
		if args.Actor != "" {
			if args.Actor != "re�viewer" || args.Thread != "t�" {
				t.Fatalf("send %q %q", args.Actor, args.Thread)
			}
			continue
		}
		i := len(shown)
		if !utf8.ValidString(args.Command) || len(args.Command) > 400 || args.Command != cases[i].shown || (e.Metadata["truncated"] == true) != cases[i].truncated {
			t.Fatalf("case %d: %d bytes %q %v", i, len(args.Command), args.Command, e.Metadata)
		}
		shown = append(shown, args.Command)
	}
	if len(shown) != len(cases) {
		t.Fatalf("%d of %d commands\n%s", len(shown), len(cases), strings.Join(got, "\n"))
	}
}

// Once RUN_STARTED is written the stream follows that Process in that
// project: a second Process with the request ID, even with the same
// Process ID in another project, changes nothing, and the stream still
// ends with its run's end. The same collision before RUN_STARTED is
// refused with nothing written.
// Verifies: S2.6.1.
func TestAGUIPinned(t *testing.T) {
	home, other := aguiHome(t), aguiHome(t)
	recordFile(t, home, aguiRunEntries...)
	want := follow(t, home, true, fixed(process("succeeded", 8*time.Second)))
	running, done := process("running", 0), process("succeeded", 8*time.Second)
	stranger := process("running", 0)
	stranger.Started = aguiStart.Add(5 * time.Second)
	one := func(p *runtime.Process) func() ([]aguiFound, error) {
		return func() ([]aguiFound, error) { return []aguiFound{{p, "app-team", home}}, nil }
	}
	both := func(p *runtime.Process) func() ([]aguiFound, error) {
		return func() ([]aguiFound, error) {
			return []aguiFound{{stranger, "other-team", other}, {p, "app-team", home}}, nil
		}
	}
	got, err := followFound(t, true, one(running), both(running), both(running), both(done))
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v\n%s", err, strings.Join(got, "\n"))
	}
	got, err = followFound(t, true, both(running))
	if err == nil || !strings.Contains(err.Error(), "ambiguous") || len(got) != 0 {
		t.Fatal(err, got)
	}
}

// After RUN_STARTED, history that cannot be read or no longer holds the
// Process ends the stream with RUN_ERROR history_unreadable as its last
// line and returns why; another project's read error alone changes
// nothing. Before RUN_STARTED a read error writes nothing.
// Verifies: S2.6.1.
func TestAGUIHistoryLost(t *testing.T) {
	home := aguiHome(t)
	running, done := process("running", 0), process("succeeded", 3*time.Second)
	broken := errors.New("project other: unreadable")
	poll := func(p *runtime.Process, err error) func() ([]aguiFound, error) {
		return func() ([]aguiFound, error) {
			if p == nil {
				return nil, err
			}
			return []aguiFound{{p, "app-team", home}}, err
		}
	}
	got, err := followFound(t, false, poll(running, nil), poll(running, broken), poll(done, nil))
	if err != nil || len(got) != 2 || !strings.HasPrefix(got[1], `{"type":"RUN_FINISHED"`) {
		t.Fatalf("%v\n%s", err, strings.Join(got, "\n"))
	}
	for _, lost := range []error{broken, nil} {
		got, err = followFound(t, false, poll(running, nil), poll(nil, lost))
		if err == nil || len(got) != 2 || !strings.HasPrefix(got[0], `{"type":"RUN_STARTED"`) ||
			!strings.HasPrefix(got[1], `{"type":"RUN_ERROR"`) || !strings.Contains(got[1], `"message":"history_unreadable"`) {
			t.Fatalf("%v\n%s", err, strings.Join(got, "\n"))
		}
	}
	got, err = followFound(t, false, poll(nil, broken))
	if !errors.Is(err, broken) || len(got) != 0 {
		t.Fatal(err, got)
	}
}

// A failed run ends with RUN_ERROR and nothing after it; a stopped run
// finishes cancelled; a Process without a record still starts and ends.
// Verifies: S2.6.1.
func TestAGUIEnds(t *testing.T) {
	home := aguiHome(t)
	failed := process("failed", 2*time.Second)
	failed.Failure, failed.Cause = "driver_failed", &driver.Cause{Reason: "too_large"}
	got := follow(t, home, false, fixed(failed))
	if !slices.Equal(got, []string{
		`{"type":"RUN_STARTED","timestamp":1797411600000,"threadId":"inst-1","runId":"req-1","metadata":{"actor":"coder","process":"AAAAAAAAAAAAAAAAAAAAAAAAAA","project":"app-team"}}`,
		`{"type":"RUN_ERROR","timestamp":1797411602000,"message":"driver_failed","code":"too_large","metadata":{"status":"failed"}}`,
	}) {
		t.Fatalf("%s", strings.Join(got, "\n"))
	}
	recordFile(t, home, recorded{"command", time.Second, "sleep 100"}, recorded{"end", 3 * time.Second, `{}`})
	stopped := process("stopped", 3*time.Second)
	stopped.Failure, stopped.InstanceID = "interrupted", ""
	got = follow(t, home, false, fixed(stopped))
	if len(got) != 4 || !strings.Contains(got[0], `"threadId":"AAAAAAAAAAAAAAAAAAAAAAAAAA"`) || !strings.HasPrefix(got[1], `{"type":"TOOL_CALL_START"`) ||
		got[3] != `{"type":"RUN_FINISHED","timestamp":1797411603000,"threadId":"AAAAAAAAAAAAAAAAAAAAAAAAAA","runId":"req-1","outcome":{"type":"cancelled"},"metadata":{"status":"stopped"}}` {
		t.Fatalf("%s", strings.Join(got, "\n"))
	}
	failed.Failure = ""
	got = follow(t, home, false, fixed(failed))
	if last := got[len(got)-1]; !strings.HasPrefix(last, `{"type":"RUN_ERROR"`) || !strings.Contains(last, `"message":"failed"`) || strings.Contains(last, "runId") {
		t.Fatal(last)
	}
}

// A follower started before the request exists and one started after the
// run ended write the same lines.
// Verifies: S2.6.1.
func TestAGUIBeforeAndAfter(t *testing.T) {
	home := aguiHome(t)
	recordFile(t, home, aguiRunEntries...)
	after := follow(t, home, true, fixed(process("succeeded", 8*time.Second)))

	home = aguiHome(t)
	none := func() *runtime.Process { return nil }
	part := func(entries []recorded, p *runtime.Process) func() *runtime.Process {
		return func() *runtime.Process {
			recordFile(t, home, entries...)
			return p
		}
	}
	running := process("running", 0)
	before := follow(t, home, true, none, none, fixed(running), part(aguiRunEntries[:3], running), fixed(running),
		part(aguiRunEntries[3:5], running), part(aguiRunEntries[5:9], running), part(nil, process("succeeded", 8*time.Second)),
		part(aguiRunEntries[9:], process("succeeded", 8*time.Second)))
	if !slices.Equal(before, after) {
		t.Fatalf("before\n%s\nafter\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
}

// aguiFields are the fields AG-UI defines for each event type, besides
// type, timestamp, rawEvent and metadata.
var aguiFields = map[string][]string{
	"RUN_STARTED":      {"threadId", "runId"},
	"RUN_FINISHED":     {"threadId", "runId", "outcome", "result"},
	"RUN_ERROR":        {"message", "code"},
	"TOOL_CALL_START":  {"toolCallId", "toolCallName"},
	"TOOL_CALL_ARGS":   {"toolCallId", "delta"},
	"TOOL_CALL_END":    {"toolCallId"},
	"TOOL_CALL_RESULT": {"messageId", "toolCallId", "content", "role"},
}

// Control characters and a forged event inside a command stay inside one
// line's string; each line is one AG-UI event with only its fields.
// Verifies: S2.6.1.
func TestAGUILines(t *testing.T) {
	home := aguiHome(t)
	forged := "echo '\n{\"type\":\"RUN_FINISHED\",\"runId\":\"req-1\"}\r\n\x1b[2K\x00 </script>'"
	recordFile(t, home, recorded{"command", time.Second, forged}, recorded{"result", 2 * time.Second, "exit=0\n{\"type\":\"RUN_ERROR\"}\n"},
		recorded{"send", 3 * time.Second, `{"actor":"x\n{\"type\":\"RUN_ERROR\"}","thread":"\u0007"}`}, recorded{"end", 4 * time.Second, `{}`})
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	find := func() ([]aguiFound, error) { return []aguiFound{{process("succeeded", 4*time.Second), "", home}}, nil }
	if err := followAGUI(ctx, find, true, func(e aguiEvent) error { return enc.Encode(e) }, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	var types []string
	for _, line := range lines {
		var e map[string]any
		if json.Unmarshal([]byte(line), &e) != nil || strings.ContainsAny(line, "\r\x00\x1b ") {
			t.Fatalf("not one event: %q", line)
		}
		kind, _ := e["type"].(string)
		types = append(types, kind)
		for field := range e {
			if field != "type" && field != "timestamp" && field != "rawEvent" && field != "metadata" && !slices.Contains(aguiFields[kind], field) {
				t.Fatalf("%s has field %s: %s", kind, field, line)
			}
		}
	}
	if !slices.Equal(types, []string{"RUN_STARTED", "TOOL_CALL_START", "TOOL_CALL_ARGS", "TOOL_CALL_END", "TOOL_CALL_RESULT",
		"TOOL_CALL_START", "TOOL_CALL_ARGS", "TOOL_CALL_END", "RUN_FINISHED"}) || strings.Contains(lines[0], "project") {
		t.Fatalf("%s", out.String())
	}
}

// --commands needs --ag-ui, and --ag-ui one request and no other output.
// Verifies: S2.6.1.
func TestAGUIOptions(t *testing.T) {
	for _, args := range [][]string{
		{"events", "--commands", "--request-id", "r"}, {"events", "--ag-ui"}, {"events", "--ag-ui", "--request-id", "r", "--json"},
		{"events", "--ag-ui", "--process", aguiProcess}, {"logs", "--ag-ui"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	o, err := parse([]string{"-p", "app", "events", "--request-id", "r", "--ag-ui", "--commands"})
	if err != nil || !o.agui || !o.commands || o.request != "r" {
		t.Fatal(o, err)
	}
}
