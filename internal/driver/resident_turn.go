package driver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"github.com/google/jsonschema-go/jsonschema"
)

func localRequest(ctx context.Context, dir, method, path string, body any) (*http.Response, error) {
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return nil, unavailable
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(data))
	if err != nil {
		return nil, unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := localClient(dir).Do(req)
	if err != nil {
		return nil, unavailable
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, unavailable
	}
	return resp, nil
}

func localJSON(ctx context.Context, dir, method, path string, in, out any) error {
	resp, err := localRequest(ctx, dir, method, path, in)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(data) > 65536 || json.Unmarshal(data, out) != nil {
		return unavailable
	}
	return nil
}

// Turn belongs to one admitted Process. The supervisor owns cleanup even
// when the caller disappears. A fixed title prevents a model-generated title.
// Satisfies: F1.9, S1.3.2.
type Turn struct {
	ID     string
	Close  func() error
	stderr *tail
}

var errCleanup = errors.New("session_cleanup_failed")

func (s *Resident) OpenTurn(process string) (*Turn, error) {
	if s.failed.Load() {
		return nil, unavailable
	}
	wd := filepath.Join(s.Dir, process)
	if os.Mkdir(wd, 0700) != nil {
		return nil, unavailable
	}
	var session struct {
		ID       string `json:"id"`
		Safety   string `json:"safety_policy"`
		Approved bool   `json:"tools_approved"`
	}
	start, cancel := context.WithTimeout(context.Background(), LocalWait)
	defer cancel()
	template := map[string]string{"title": "Manager", "working_dir": wd, "safety_policy": "restricted"}
	if localJSON(start, s.Dir, http.MethodPost, "/api/sessions", template, &session) != nil || !sessionID.MatchString(session.ID) {
		_ = os.RemoveAll(wd)
		return nil, unavailable
	}
	turn := &Turn{ID: session.ID, stderr: &s.stderr, Close: func() error {
		defer os.RemoveAll(wd)
		stop, release := context.WithTimeout(context.Background(), LocalWait)
		defer release()
		var reply struct{ Message string }
		// The engine waits for the session to stop, inside LocalWait.
		path := "/api/sessions/" + session.ID + "?wait=true&timeout=20s"
		if localJSON(stop, s.Dir, http.MethodDelete, path, nil, &reply) != nil {
			// A 202 response leaves execution uncertain. Refuse further
			// turns until restart without interrupting sibling sessions.
			s.failed.Store(true)
			return errCleanup
		}
		return nil
	}}
	if session.Safety != "restricted" || session.Approved {
		_ = turn.Close()
		return nil, unavailable
	}
	return turn, nil
}

func (t *Task) runResident(ctx context.Context, body []byte, schema *jsonschema.Resolved) (result json.RawMessage, err error) {
	turn, err := t.OpenTurn()
	if err != nil {
		return nil, unavailable
	}
	defer func() {
		if err != nil {
			t.words.stderr = turn.stderr.bytes()
		}
		if turn.Close() != nil {
			result, err = nil, errCleanup
		}
	}()
	if !sessionID.MatchString(turn.ID) {
		return nil, unavailable
	}
	path := "/api/sessions/" + turn.ID + "/agent/" + t.teamName()
	body = agentInput(body)
	t.Usage.frame(len(t.profile.runInstruction()) + len(body))
	input := map[string]any{"messages": []map[string]string{{"role": "user", "content": string(body)}}}
	resp, err := localRequest(ctx, t.ResidentDir, http.MethodPost, path, input)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if typ, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || typ != "text/event-stream" {
		return nil, fail("invalid_response", "unreadable")
	}
	return t.readStream(resp.Body, turn.ID, schema)
}

// Docker Agent's API wraps each JSON event in exactly one SSE data line.
// Bind the session before publishing even a preview to the application.
func (t *Task) readStream(src io.Reader, id string, schema *jsonschema.Resolved) (json.RawMessage, error) {
	events := agentEvents{task: t, pending: make(map[string]string), expected: id}
	reader := &io.LimitedReader{R: src, N: maxOutput + 1}
	scan := bufio.NewScanner(reader)
	scan.Buffer(nil, maxOutput+1)
	for scan.Scan() {
		line := scan.Bytes()
		if len(line) == 0 {
			continue
		}
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok {
			return nil, fail("invalid_response", "unreadable")
		}
		events.consume(data)
		if events.failure != nil {
			return nil, events.failure
		}
	}
	if reader.N == 0 {
		return nil, fail("response_too_large", "too_large")
	}
	if scan.Err() != nil {
		return nil, fail("driver_failed", "disconnected")
	}
	return events.result(schema)
}
