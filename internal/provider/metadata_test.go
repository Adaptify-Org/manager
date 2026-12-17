package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestOptionalMetadata(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"usage":{"input_tokens":144},"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer s.Close()
	model, err := Chat(s.URL+"/v1", "fixture", "exact")
	if err != nil {
		t.Fatal(err)
	}
	got, err := model(t.Context(), harness.Request{Prompt: "hi"})
	if err != nil || got.Answer != "ok" || got.Tokens.String() != "Context (last input): 144 / unknown tokens" {
		t.Fatal(got, err)
	}
	for _, usage := range []string{`null`, `{"prompt_tokens":-9}`, `{"prompt_tokens":"123"}`, `{"total_tokens":900}`, `{"prompt_tokens":0}`} {
		got, err := decision([]byte(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":` + usage + `}`))
		if err != nil || got.Answer != "ok" || got.Tokens.Input != 0 {
			t.Fatal(got, err)
		}
	}
}

// Verifies: S2.7.6.
func TestExactModelWindow(t *testing.T) {
	file := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(file, []byte(`{"models":[{"slug":"exact","context_window":27100,"max_context_window":999000}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := CatalogWindow(file, "exact")
	if err != nil || got != 27100 {
		t.Fatal(got, err)
	}
	if _, err := CatalogWindow(file, "ex"); err == nil {
		t.Fatal("matched prefix")
	}
	if got := window(strings.NewReader(`{"data":[{"id":"exact","max_tokens":4096,"max_context_window":8888},{"id":"other","context_window":777}]}`), "exact", false); got != 0 {
		t.Fatal("invented capacity", got)
	}
}
