package cli

import (
	"testing"

	"manager/internal/project"
	"manager/runtime"
)

// Text from a run or a model reaches the operator's terminal only in
// visible form: an escape sequence that would erase its line, a carriage
// return, a C1 control, a direction override, a line or paragraph
// separator and a byte that is not UTF-8 all show as escapes, a backslash
// shows doubled so a typed \x1b differs from an escaped ESC, and other
// text stays as it is.
// Verifies: S1.13.1.
func TestVisible(t *testing.T) {
	// u writes the escape of a code point above 0xff.
	u := func(code, rest string) string { return `\u` + code + rest }
	for in, want := range map[string]string{
		"echo hi\x1b[2K\r$ ls":             `echo hi\x1b[2K\x0d$ ls`,
		"tab\there\x7f":                    `tab\x09here\x7f`,
		"c1 \xc2\x9b2K":                    "c1 " + u("009b", "2K"),
		"rtl \xe2\x80\xaeobil":             "rtl " + u("202e", "obil"),
		"line\xe2\x80\xa8para\xe2\x80\xa9": "line" + u("2028", "para") + u("2029", ""),
		"bad \xff byte":                    `bad \xff byte`,
		`typed \x1b, real ` + "\x1b":       `typed \\x1b, real \x1b`,
		"plain ünïcode – ok":               "plain ünïcode – ok",
	} {
		if got := visible(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	if got := commandLine("printf ok\x1b[1A\x1b[2K\nsecond\n"); got != `$ printf ok\x1b[1A\x1b[2K (+1 more line)` {
		t.Error(got)
	}
}

// The permission prompt is what the operator reads before typing a code,
// so every field shows in visible form: a path the model chose with an
// escape sequence in it can neither clear the screen nor rewrite the
// prompt, and the preview of the private file keeps its lines.
// Verifies: S1.13.1.
func TestPermissionPrompt(t *testing.T) {
	q := runtime.Permission{ID: "ABCDEF234567", Actor: "asker", Tool: "manager.read", Volume: "blue",
		Target: "/workspace/\x1b[2J\x1b[Hok\rREADME.md", Reason: "review\x1b[8m"}
	want := "\nManager permission ABCDEF234567\none  asker → blue:/workspace/\\x1b[2J\\x1b[Hok\\x0dREADME.md  manager.read (review\\x1b[8m)\n" +
		"The file contents will be sent to the model.\nType once ABCDEF, run ABCDEF, always ABCDEF, or Enter to deny > "
	if got := permissionPrompt(project.Project{Name: "one"}, q, "ABCDEF"); got != want {
		t.Fatalf("%q", got)
	}
	if got := visibleLines("version: 1\n  \"a\x1b[2Jb\"\n"); got != "version: 1\n  \"a\\x1b[2Jb\"\n" {
		t.Fatalf("%q", got)
	}
}
