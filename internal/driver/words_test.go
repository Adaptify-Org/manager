package driver

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Only the end of what an engine said is kept, on both paths: a one-shot
// run's stderr as it is written and a resident server's stderr, and an
// error message. A run that succeeded keeps none.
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
	// A child the engine left behind holds stderr open for 5 seconds. The
	// words of the failed run wait only the run's WaitDelay for it, far
	// less than the child's 5 seconds, and a run that succeeded no time.
	for _, failed := range []bool{true, false} {
		left := exec.Command("/bin/sh", "-c", "sleep 5 & echo before >&2; exit 3")
		left.WaitDelay = 100 * time.Millisecond
		kept, start := captureStderr(left), time.Now()
		if left.Run() == nil {
			t.Fatal("the engine did not fail")
		}
		if got := kept(failed); failed && string(got) != "before\n" || time.Since(start) > 4*time.Second {
			t.Fatal(failed, string(got), time.Since(start))
		}
	}
	var task Task
	task.words.keep("", long)
	for _, got := range [][]byte{server.bytes(), read(true), task.words.message} {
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
