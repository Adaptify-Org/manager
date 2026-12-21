package direct

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gohand "github.com/SARTHAK2511/GoHand"
	"manager/internal/harness"
)

// Verifies: S2.7.6.
func TestChatGPTBinding(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("MANAGER_HOME", filepath.Join(t.TempDir(), "state"))
	t.Setenv("FREEHAND_AUTH_BASE", "")
	t.Setenv("FREEHAND_HOME", t.TempDir())
	t.Setenv("MANAGER_BASE_URL", "")
	t.Setenv("MANAGER_API_KEY", "")
	t.Setenv("MANAGER_MODEL", "")
	t.Setenv("KB_OPENAI_BASE_URL", "http://127.0.0.1:1/v1")
	t.Setenv("KB_API_KEY_OPENAI", "not-a-plan")
	if err := Run([]string{"--chatgpt", "-p", "test"}); err == nil || !strings.Contains(err.Error(), "manager harness login") {
		t.Fatal("missing login did not fail locally", err)
	}
	dir, err := harnessDir("chatgpt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "auth.json")
	write := func(subject, token string) {
		t.Helper()
		raw := fmt.Sprintf(`{"active":%q,"accounts":{%q:{"subject":%q,"client_id":"issued","issuer":"https://auth.openai.com","access_token":%q,"refresh_token":"private-refresh","plan_usage":true,"expires_at":4102444800}}}`, subject, subject, subject, token)
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first", "private-token")
	id, err := chatGPTIdentity()
	if err != nil || len(id) != 64 {
		t.Fatal(err)
	}
	var output strings.Builder
	if err := chatGPTAction("status", &output); err != nil || !strings.Contains(output.String(), id[:8]) || strings.Contains(output.String(), "private") {
		t.Fatal("bad status", err)
	}
	s, err := openSession("chatgpt", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	h := new(harness.Harness)
	bind := func(key string) error { return s.bind(h, "chatgpt:"+chatGPTBase, key, "gpt-6.3-astra") }
	if err := bind(id); err != nil {
		t.Fatal(err)
	}
	write("first", "rotated-token")
	if token, err := chatGPTToken(id, false); err != nil || token != "rotated-token" {
		t.Fatal("token did not rotate", err)
	}
	if same, err := chatGPTIdentity(); err != nil || same != id || bind(same) != nil {
		t.Fatal("rotation broke binding", err)
	}
	write("other", "different")
	if other, err := chatGPTIdentity(); err != nil || other == id || bind(other) == nil {
		t.Fatal("account substitution", err)
	}
	if _, err := chatGPTToken(id, false); err == nil {
		t.Fatal("reused changed account")
	}
	data, _ := json.Marshal(s.saved)
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "first") {
		t.Fatal("auth persisted in session")
	}
	t.Setenv("MANAGER_API_KEY", "conflict")
	if err := Run([]string{"--chatgpt", "-p", "ask"}); err == nil || !strings.Contains(err.Error(), "unset MANAGER") {
		t.Fatal("mixed credentials", err)
	}
	t.Setenv("FREEHAND_AUTH_BASE", "http://127.0.0.1:1")
	if _, err := chatGPTIdentity(); err == nil {
		t.Fatal("accepted foreign auth issuer")
	}
	t.Setenv("FREEHAND_AUTH_BASE", "")
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if _, err := chatGPTIdentity(); err == nil {
		t.Fatal("followed credential symlink")
	}
}

// Verifies: S2.7.6.
func TestChatGPTTransportGuard(t *testing.T) {
	called := false
	for _, h := range []gohand.Host{
		{Base: "http://127.0.0.1:1/v1", Protocol: "openai-responses"},
		{Base: chatGPTBase, Protocol: "openai-chat"},
		{Base: chatGPTBase, Protocol: "openai-responses", Key: "other"},
	} {
		h.Model = "gpt-6.3-astra"
		h.ChatGPT = func(bool) (string, error) { called = true; return "", nil }
		if _, _, err := h.Submit(t.Context(), gohand.Snapshot{}, "ask"); err == nil || !strings.Contains(err.Error(), "direct OpenAI Responses") || called {
			t.Fatal("unsafe token destination", err)
		}
	}
}
