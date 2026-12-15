package driver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// The operator socket accepts a typed task and reports completion. It
// does not serve answers. Only the application's authorized reader can
// supply the separate answer record. Never expose the socket to an agent.
func (c connection) review(ctx context.Context, lease *os.File, id, prompt string) (json.RawMessage, error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", c.Socket)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	call := func(method, path, body string) (string, error) {
		req, err := http.NewRequestWithContext(ctx, method, "http://cortexos/"+path, strings.NewReader(body))
		if err != nil {
			return "", fail("driver_failed", "setup")
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "text/plain")
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", errors.New("driver_unavailable")
		}
		defer resp.Body.Close()
		// CortexOS answers a review with a short verdict. 4 KiB holds it and
		// keeps a broken service from filling memory.
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
		switch {
		case err != nil:
			return "", fail("driver_failed", "disconnected")
		case len(data) > 4096:
			return "", fail("driver_failed", "too_large")
		case resp.StatusCode != http.StatusOK:
			return "", fail("driver_failed", "engine_error")
		}
		return strings.TrimSpace(string(data)), nil
	}
	if _, err := call(http.MethodPost, "run?type=goldfish&name="+id, prompt); err != nil {
		return nil, err
	}
	for {
		state, err := call(http.MethodGet, "wait?name="+id, "")
		if err != nil {
			return nil, err
		}
		if state == "state done" {
			break
		}
		if state != "state open" {
			return nil, errors.New("review_failed")
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("interrupted")
		case <-time.After(100 * time.Millisecond):
		}
	}
	path := "/answers/" + id
	data, err := c.answer(ctx, lease, path)
	if err != nil {
		return nil, errors.New("answer_unavailable")
	}
	var record struct {
		Path     string `json:"path"`
		Kind     string `json:"kind"`
		Content  string `json:"content"`
		Encoding string `json:"content_encoding"`
	}
	if json.Unmarshal(data, &record) != nil || record.Path != path || record.Kind != "answer" ||
		record.Encoding != "utf-8" || strings.TrimSpace(record.Content) == "" {
		return nil, errors.New("invalid_answer")
	}
	return json.Marshal(record)
}
