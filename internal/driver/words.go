package driver

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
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

// captureStderr gives a one-shot engine run an unnamed private file for its
// stderr. Unlike a pipe, a file never holds the run open for a child the
// engine left behind, and it is whole once the engine has exited. It grows
// only for the run's length. read returns its end and closes it.
func captureStderr(cmd *exec.Cmd) (read func() []byte) {
	f, err := os.CreateTemp("", "manager-stderr-")
	if err != nil {
		return func() []byte { return nil }
	}
	_ = os.Remove(f.Name())
	cmd.Stderr = f
	return func() []byte {
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil
		}
		from := max(0, info.Size()-engineTail)
		b := make([]byte, info.Size()-from)
		n, _ := f.ReadAt(b, from)
		return b[:n]
	}
}

// tail keeps the last engineTail bytes written to it. A resident server
// writes its stderr for its whole life, so a turn reads only its end. The
// server's goroutine writes while a turn reads.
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
