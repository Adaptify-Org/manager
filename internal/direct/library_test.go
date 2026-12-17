package direct

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"manager/internal/harness"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Verifies: S2.7.6.
func TestSessionLibrary(t *testing.T) {
	t.Chdir(t.TempDir())
	_, n := testEngine(t, func(_ int, _ string) string { return doneReply })
	if err := Run([]string{"-p", "first title"}); err != nil {
		t.Fatal(err)
	}
	root, _ := stateDir("", "")
	rows, err := sessionRows(root)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	id := rows[0].ID
	if err := Run([]string{"-c", "--fork", "-p", "branch only"}); err != nil {
		t.Fatal(err)
	}
	rows, err = sessionRows(root)
	if err != nil || len(rows) != 2 || rows[0].Exchanges != 2 || rows[1].Exchanges != 1 || rows[0].ID == id {
		t.Fatal(rows, err)
	}
	var output bytes.Buffer
	if err := (options{action: "sessions"}).library(nil, &output); err != nil || !strings.Contains(output.String(), "first title") {
		t.Fatal(err, output.String())
	}
	output.Reset()
	if err := (options{action: "export"}).library([]string{id}, &output); err != nil || !json.Valid(output.Bytes()) || strings.Contains(output.String(), "branch only") || strings.Contains(output.String(), "Binding") {
		t.Fatal(err, output.String())
	}
	if err := (options{action: "delete"}).library([]string{id}, io.Discard); err == nil {
		t.Fatal("no confirmation")
	}
	del := options{action: "delete", yes: true}
	if err := del.library([]string{id[:7]}, io.Discard); err == nil {
		t.Fatal("prefix deleted")
	}
	locked, err := openSession("", "", id, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := del.library([]string{id}, io.Discard); err == nil {
		t.Fatal("deleted active session")
	}
	locked.close()
	if err := del.library([]string{id}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, id)); !os.IsNotExist(err) || n.Load() != 2 {
		t.Fatal(err, n.Load())
	}
	if err := Run([]string{"-c", "-p", "resume fork"}); err != nil {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6.
func TestRetryAfterWrite(t *testing.T) {
	for _, code := range []int{503, 400, 429, 500, 502} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
			var n atomic.Int32
			var previous string
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					io.WriteString(w, `{"data":[]}`)
					return
				}
				b, _ := io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				switch n.Add(1) {
				case 1:
					io.WriteString(w, batch("echo once >>changes"))
				case 2:
					previous = string(b)
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(code)
					io.WriteString(w, `{"error":{"message":"fixture-key"}}`)
				default:
					if string(b) != previous {
						t.Error("request changed")
					}
					io.WriteString(w, doneReply)
				}
			}))
			defer s.Close()
			t.Setenv("MANAGER_BASE_URL", s.URL+"/v1")
			t.Setenv("MANAGER_API_KEY", "fixture-key")
			t.Setenv("MANAGER_MODEL", "fixture")
			err := Run([]string{"--shell", "--trace", "-p", "write"})
			data, _ := os.ReadFile("changes")
			if string(data) != "once\n" {
				t.Fatal("repeated effect", string(data))
			}
			if code != 503 {
				if err == nil || n.Load() != 2 {
					t.Fatal(err, n.Load())
				}
				root, _ := stateDir("local-shell", "")
				rows, e := sessionRows(root)
				if e != nil || len(rows) != 1 || rows[0].Exchanges != 0 {
					t.Fatal("lost trace checkpoint or committed failure", rows, e)
				}
				var failed bytes.Buffer
				if e := (options{shell: true, action: "trace"}).library([]string{rows[0].ID}, &failed); e != nil || strings.Contains(failed.String(), "fixture-key") {
					t.Fatal("lost or unsafe trace", e)
				}
				return
			}
			if err != nil || n.Load() != 3 {
				t.Fatal(err, n.Load())
			}
			root, _ := stateDir("local-shell", "")
			rows, _ := sessionRows(root)
			if len(rows) != 1 {
				t.Fatal(rows)
			}
			var out bytes.Buffer
			if err := (options{shell: true, action: "trace"}).library([]string{rows[0].ID}, &out); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "fixture-key") || !strings.Contains(out.String(), `"Status":503`) || !strings.Contains(out.String(), "prompt_tokens") && !strings.Contains(out.String(), "input_tokens") || bytes.Count(out.Bytes(), []byte("\n")) != 3 {
				t.Fatal("wrong trace coverage")
			}
		})
	}
}

// Verifies: S2.7.6.
func TestModelDiscoveryAndPrivacy(t *testing.T) {
	payload := `{"messages":[{"role":"assistant","content":"visible","reasoning_content":"private"},{"role":"user","content":[{"type":"image_url","image_url":{"url":"private"}},{"type":"text","text":"key-123"}]}],"other":{"api_key":"private"}}`
	result := string(publicData(payload, "key-123"))
	if strings.Contains(result, "private") || strings.Contains(result, "key-123") || !strings.Contains(result, "visible") {
		t.Fatal(result)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("wrong catalog route")
		}
		io.WriteString(w, `{"data":[{"id":"z"},{"id":"a"},{"id":"z"},{"id":"bad\nname"}]}`)
	}))
	defer s.Close()
	list, err := modelList(t.Context(), s.URL+"/v1", "fixture-key", "openai-chat")
	if err != nil || strings.Join(list, ",") != "a,z" {
		t.Fatal(list, err)
	}
	if err := Run([]string{"--effort", "invalid"}); err == nil {
		t.Fatal("bad effort accepted")
	}
}

// Verifies: S2.7.6.
func TestDirectEffort(t *testing.T) {
	_, _ = testEngine(t, func(_ int, body string) string {
		var q struct {
			Effort string `json:"reasoning_effort"`
		}
		if json.Unmarshal([]byte(body), &q) != nil || q.Effort != "high" {
			t.Error("missing requested effort")
		}
		return doneReply
	})
	if err := Run([]string{"--model", "gpt-6-luna", "--effort", "high", "-p", "reason"}); err != nil {
		t.Fatal(err)
	}
}

// Verifies: S2.7.6.
func TestInterruptedStreamNotRetried(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
	}))
	defer server.Close()
	c := conversation{Harness: &harness.Harness{}, modelID: "fixture", streaming: true, engine: &engine{base: server.URL, key: "key", lookup: func(context.Context) int64 { return 0 }, state: &engineState{}}}
	_, err := (&Chat{c: &c}).Submit(t.Context(), "ask", func(Update) {})
	if err == nil || calls.Load() != 1 || len(c.Context) > 0 {
		t.Fatal(err, calls.Load())
	}
}
