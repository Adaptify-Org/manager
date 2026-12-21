package driver

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// engineTail bounds what Manager keeps of an engine's own words about a
// failed run: the end of its stderr and the end of its error message.
// 16 KiB holds an error with the lines that led to it, such as a stack
// trace or a provider's reply. Older output does not explain the failure,
// and the bound keeps an engine that logs for hours from growing the file.
const engineTail = 16 << 10

// last is the end of b within engineTail bytes.
func last(b []byte) []byte { return b[max(0, len(b)-engineTail):] }

// engineWords is what an engine itself said about a run: the end of its
// stderr and the message of its last error event. It may quote a
// provider's reply or name the account, so it leaves the driver only
// through EngineWords, for the operator's private file.
// Satisfies: F1.7.
type engineWords struct {
	stderr  []byte
	message []byte
}

// keep holds an error event's message, its parts one per line.
func (w *engineWords) keep(parts ...string) {
	w.message = bytes.Clone(last([]byte(strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n"))))
}

// EngineWords returns what the engine itself said about this run, or nil
// when it said nothing. Only the operator's private file may hold it: never
// a result, an event, history, a record or the model's input.
func (t *Task) EngineWords() []byte {
	w := t.words
	if len(w.stderr) == 0 && len(w.message) == 0 {
		return nil
	}
	var b bytes.Buffer
	if len(w.message) != 0 {
		b.WriteString("== error message, its end ==\n")
		b.Write(w.message)
		b.WriteString("\n")
	}
	if len(w.stderr) != 0 {
		b.WriteString("== stderr, its end ==\n")
		b.Write(w.stderr)
	}
	return b.Bytes()
}

// captureStderr keeps the end of a one-shot engine run's stderr in memory
// while the engine writes it, so an engine that logs until its deadline
// holds no more than engineTail of memory and nothing on disk. The engine
// writes to Manager's own pipe, an *os.File, so the run never waits on it
// for a child the engine left behind. read returns the end once the run
// has ended. For a failed run it first waits for the rest of the output,
// up to the run's WaitDelay, the time Manager already gives a run's pipes
// to close. A run that succeeded keeps no words, so it never waits.
func captureStderr(cmd *exec.Cmd) (read func(failed bool) []byte) {
	r, w, err := os.Pipe()
	if err != nil {
		return func(bool) []byte { return nil }
	}
	cmd.Stderr = w
	var kept tail
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(&kept, r)
	}()
	return func(failed bool) []byte {
		w.Close()
		if failed {
			// As with exec's own WaitDelay, zero waits for the end.
			var expired <-chan time.Time
			if cmd.WaitDelay > 0 {
				expired = time.After(cmd.WaitDelay)
			}
			select {
			case <-done:
			case <-expired:
			}
		}
		r.Close()
		<-done
		return kept.bytes()
	}
}

// tail keeps the last engineTail bytes written to it. An engine writes its
// stderr for its whole run, and a resident server for its whole life, so
// only the end is kept. The engine's writes may come while a turn reads.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (w *tail) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.data = append(w.data, last(p)...)
	if extra := len(w.data) - engineTail; extra > 0 {
		w.data = append(w.data[:0], w.data[extra:]...)
	}
	return len(p), nil
}

func (w *tail) bytes() []byte {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Clone(w.data)
}
