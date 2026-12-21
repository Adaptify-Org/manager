package direct

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"
)

// Each session has a private directory outside the project.
// A failed save must not alter command status, trigger a retry or claim a full log.
type previewLogs struct {
	mu    sync.Mutex
	dir   string
	root  *os.Root
	count int
}

func (s *previewLogs) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.root != nil {
		s.root.Close()
		os.RemoveAll(s.dir)
		s.root = nil
	}
}

func (s *previewLogs) preview(w *compactOutput) string {
	return s.commandPreview(w, "", "")
}

func (s *previewLogs) commandPreview(w *compactOutput, command, status string) string {
	text := w.preview()
	if s == nil {
		return text
	}
	if w.overflow != nil {
		return text + "\n[full output unavailable: exceeds 256 KiB]"
	}
	if len(w.raw) <= 2*previewEdge+previewMiddle || !utf8.Valid(w.raw) || bytes.IndexByte(w.raw, 0) >= 0 || text == string(w.raw) {
		return text
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.count >= 8 {
		return text + "\n[full output unavailable: session limit]"
	}
	fail := text + "\n[full output unavailable: storage error]"
	if s.root == nil {
		dir, err := os.MkdirTemp("", "manager-output-")
		if err != nil {
			return fail
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			os.Remove(dir)
			return fail
		}
		s.root, s.dir = root, dir
	}
	name := rand.Text() + ".log"
	f, err := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fail
	}
	_, err = f.Write(w.raw)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		s.root.Remove(name)
		return fail
	}
	s.count++
	text = savedPreview(command, status, string(w.raw), text)
	return text + fmt.Sprintf("\n[session output: %d bytes, %q]", len(w.raw), filepath.Join(s.dir, name))
}
