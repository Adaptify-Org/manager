package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Verifies: S2.7.6.
func TestCenterContext(t *testing.T) {
	c := offlineCenter(t)
	exe := filepath.Join(os.Getenv("MANAGER_HOME"), "claude")
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(data), `echo '{"type":"result"`, `case "$body" in *'measure usage'*)
 echo '{"type":"result","session_id":"01234567-abcd-1234-dead-0123456789ab","subtype":"success","stop_reason":"end_turn","is_error":false,"result":"offline reply","usage":{"input_tokens":50,"output_tokens":8,"cache_read_input_tokens":600,"cache_creation_input_tokens":25}}'
 exit 0;; esac
echo '{"type":"result"`, 1)
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.initialChat(); err != nil || c.chat == nil {
		t.Fatal(err)
	}
	ch := c.chat
	press(c, "/context\r")
	if ch.inspect == nil || ch.session != nil || !strings.Contains(screenText(t, c, 38, 11), "Replay: 0 exchanges") {
		t.Fatal("empty inspector sent or failed to open")
	}
	press(c, "ayr\x1b")
	if ch.inspect != nil || ch.adapt || !ch.editing {
		t.Fatal("context allowed signature edit")
	}
	press(c, "offline prompt\r")
	if c.chatResult() == nil {
		t.Fatal("not sent", ch.failure)
	}
	ch.finish(<-c.chatResult())
	if ch.failure != "" {
		t.Fatal(ch.failure)
	}
	press(c, "/context\r")
	if !strings.Contains(screenText(t, c, 80, 22), "Last turn input: unknown") {
		t.Fatal("guessed usage")
	}
	press(c, "\x1bmeasure usage\r")
	if c.chatResult() == nil {
		t.Fatal("not sent", ch.failure)
	}
	ch.finish(<-c.chatResult())
	press(c, "my draft\x1b/context\r")
	got := screenText(t, c, 90, 25)
	for _, want := range []string{"Replay: 2 exchanges", "Last turn input: 675 tokens", "not window usage", "offline prompt", "offline reply"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "my draft") || c.chatResult() != nil {
		t.Fatal("unsent text in replay")
	}
	press(c, "\x1b")
	if ch.draft.GetText() != "my draft" || len(ch.turns) != 2 {
		t.Fatal("draft or history changed")
	}
}
