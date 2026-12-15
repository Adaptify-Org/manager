package cli

import "testing"

// Text from a run reaches the operator's terminal only in visible form: an
// escape sequence that would erase its line, a carriage return, a C1
// control, a direction override and a byte that is not UTF-8 all show as
// escapes, and other text stays as it is.
// Verifies: S1.13.1.
func TestVisible(t *testing.T) {
	// u writes the escape of a code point above 0xff.
	u := func(code, rest string) string { return `\u` + code + rest }
	for in, want := range map[string]string{
		"echo hi\x1b[2K\r$ ls": `echo hi\x1b[2K\x0d$ ls`,
		"tab\there\x7f":        `tab\x09here\x7f`,
		"c1 \xc2\x9b2K":        "c1 " + u("009b", "2K"),
		"rtl \xe2\x80\xaeobil": "rtl " + u("202e", "obil"),
		"bad \xff byte":        `bad \xff byte`,
		"plain ünïcode – ok":   "plain ünïcode – ok",
	} {
		if got := visible(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	if got := commandLine("printf ok\x1b[1A\x1b[2K\nsecond\n"); got != `$ printf ok\x1b[1A\x1b[2K (+1 more line)` {
		t.Error(got)
	}
}
