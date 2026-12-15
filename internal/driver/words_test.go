package driver

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// Only the end of what an engine said is kept, on both paths: a one-shot
// run's stderr file and a resident server's stderr, and an error message.
// Verifies: F1.7.
func TestEngineWordsTail(t *testing.T) {
	long := strings.Repeat("a", 3*engineTail) + "the end"
	var server tail
	for i := 0; i < len(long); i += 1000 {
		server.Write([]byte(long[i:min(i+1000, len(long))]))
	}
	cmd := exec.Command("/bin/sh", "-c", "printf %s \"$0\" >&2; exit 3", long)
	read := captureStderr(cmd)
	if cmd.Run() == nil {
		t.Fatal("the engine did not fail")
	}
	var task Task
	task.words.keep("", long)
	for _, got := range [][]byte{server.bytes(), read(), task.words.message} {
		if len(got) != engineTail || !bytes.HasSuffix(got, []byte("the end")) {
			t.Fatal(len(got))
		}
	}
	task.words.stderr = []byte("stderr words")
	if words := string(task.EngineWords()); !strings.Contains(words, "the end\n") || !strings.HasSuffix(words, "stderr words") {
		t.Fatal(words)
	}
	if (&Task{}).EngineWords() != nil {
		t.Fatal("words from an engine that said nothing")
	}
}
