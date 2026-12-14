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
	"time"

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

// runResident gives one Process a fresh session in the attached Agent. A fixed
// title avoids model-driven title generation. Delete even on cancellation.
// Satisfies: F1.9, S1.3.2.
func (t *Task) runResident(ctx context.Context, body []byte, schema *jsonschema.Resolved) (result json.RawMessage, err error) {
	dir := t.ResidentDir
	wd := filepath.Join(dir, t.ProcessID)
	if os.Mkdir(wd, 0700) != nil {
		return nil, unavailable
	}
	defer os.RemoveAll(wd)
	var session struct {
		ID       string `json:"id"`
		Safety   string `json:"safety_policy"`
		Approved bool   `json:"tools_approved"`
	}
	start, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	template := map[string]string{"title": "Manager", "working_dir": wd, "safety_policy": "restricted"}
	if localJSON(start, dir, http.MethodPost, "/api/sessions", template, &session) != nil || !sessionID.MatchString(session.ID) {
		return nil, unavailable
	}
	path := "/api/sessions/" + session.ID
	defer func() {
		stop, release := context.WithTimeout(context.Background(), 3*time.Second)
		defer release()
		var reply struct{ Message string }
		if localJSON(stop, dir, http.MethodDelete, path+"?wait=true&timeout=2s", nil, &reply) != nil && err == nil {
			result, err = nil, errors.New("session_cleanup_failed")
		}
	}()
	if session.Safety != "restricted" || session.Approved {
		return nil, unavailable
	}
	body = agentInput(body)
	t.Usage.frame(len(instruction) + len(body))
	input := map[string]any{"messages": []map[string]string{{"role": "user", "content": string(body)}}}
	resp, err := localRequest(ctx, dir, http.MethodPost, path+"/agent/"+teamName(t.MCP.Tools), input)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if typ, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || typ != "text/event-stream" {
		return nil, errors.New("invalid_response")
	}
	return t.readStream(resp.Body, session.ID, schema)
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
			return nil, errors.New("invalid_response")
		}
		events.consume(data)
		if events.failure != nil {
			return nil, events.failure
		}
	}
	if reader.N == 0 {
		return nil, errors.New("response_too_large")
	}
	if scan.Err() != nil {
		return nil, errors.New("driver_failed")
	}
	return events.result(schema)
}
