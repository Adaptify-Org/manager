// Satisfies: S2.7.6.
package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"manager/internal/privatejson"
	"manager/internal/provider"
)

func (o options) models(p preferences, interactive bool) error {
	base, key := os.Getenv("MANAGER_BASE_URL"), os.Getenv("MANAGER_API_KEY")
	if base == "" && key == "" && interactive && os.Getenv("MANAGER_MODEL") == "" && o.protocol == "openai-chat" {
		// Discovery must not implicitly borrow an unconfirmed local credential.
		local, token := os.Getenv("KB_OPENAI_BASE_URL"), os.Getenv("KB_API_KEY_OPENAI")
		if p.Model != "" && p.Gateway == fingerprint(p.dir, local, token) {
			base, key = local, token
		}
	}
	list, err := modelList(context.Background(), base, key, o.protocol)
	if err != nil {
		return err
	}
	for _, id := range list {
		fmt.Println(display(id))
	}
	return nil
}

func modelList(ctx context.Context, base, key, protocol string) ([]string, error) {
	if _, err := provider.ModelWindow(base, key, "catalog"); err != nil {
		return nil, errors.New("set MANAGER_BASE_URL and MANAGER_API_KEY or confirm a local gateway in interactive chat first")
	}
	base = strings.TrimRight(base, "/")
	if protocol == "anthropic" && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, errors.New("invalid model endpoint")
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", u.JoinPath("models").String(), nil)
	if err != nil {
		return nil, errors.New("invalid model endpoint")
	}
	if protocol == "anthropic" {
		r.Header.Set("x-api-key", key)
		r.Header.Set("anthropic-version", "2023-06-01")
	} else {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	if err != nil {
		return nil, errors.New("model catalog unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("model catalog returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	var result struct {
		Data   []struct{ ID string }
		Models []struct{ Slug, Visibility string }
	}
	if err != nil || len(data) > 2<<20 || json.Unmarshal(data, &result) != nil {
		return nil, errors.New("invalid model catalog")
	}
	if protocol == "chatgpt" && result.Models != nil {
		result.Data = nil
		for _, m := range result.Models {
			if m.Visibility == "" || m.Visibility == "list" {
				result.Data = append(result.Data, struct{ ID string }{m.Slug})
			}
		}
	}
	var ids []string
	seen := map[string]bool{}
	for _, entry := range result.Data {
		id := entry.ID
		if id != "" && len(id) <= 512 && display(id) == id && !strings.ContainsAny(id, "\r\n\t") && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil, errors.New("provider returned no model IDs")
	}
	return ids, nil
}

func (chat *Chat) Models(ctx context.Context) ([]string, error) {
	if chat.c == nil || chat.c.engine == nil {
		return nil, errors.New("model discovery needs GoHand")
	}
	e := chat.c.engine
	if e.protocol == "chatgpt" {
		return chatGPTModels(ctx, e.key)
	}
	return modelList(ctx, e.base, e.key, e.protocol)
}

// Capture model bodies, not headers. Omit known non-public fields, inline
// images and the configured key. Arbitrary user and tool text is sensitive.
// Failed attempts retain their request and status but no raw error body.
type diagnostic struct {
	At                time.Time
	Status            int
	Millis            int64
	Request, Response json.RawMessage
}

func publicData(raw, secret string) json.RawMessage {
	if raw == "" {
		return nil
	}
	var tree any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&tree) != nil {
		return nil
	}
	var scrub func(any) any
	scrub = func(v any) any {
		switch t := v.(type) {
		case map[string]any:
			switch t["type"] {
			case "reasoning", "thinking", "redacted_thinking", "input_image", "image", "image_url":
				return "[omitted]"
			}
			for k, x := range t {
				switch strings.ToLower(k) {
				case "reasoning_content", "reasoning_details", "thinking", "encrypted_content", "authorization", "api_key", "x-api-key", "signature":
					delete(t, k)
				case "reasoning":
					if _, ok := x.(map[string]any); !ok {
						delete(t, k)
					} else {
						t[k] = scrub(x)
					}
				default:
					t[k] = scrub(x)
				}
			}
		case []any:
			for i, x := range t {
				t[i] = scrub(x)
			}
		case string:
			if secret != "" {
				return strings.ReplaceAll(t, secret, "[redacted]")
			}
		}
		return v
	}
	b, err := json.Marshal(scrub(tree))
	if err != nil {
		return nil
	}
	return b
}
func tracePaths(dir string) ([]string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "trace-") && strings.HasSuffix(f.Name(), ".json") {
			paths = append(paths, filepath.Join(dir, f.Name()))
		}
	}
	return paths, nil
}
func (c *conversation) recordTrace(request, reply string, status int, ms int64, secret string) {
	s := c.session
	at := time.Now().UTC()
	record := diagnostic{at, status, ms, publicData(request, secret), publicData(reply, secret)}
	data, err := json.Marshal(record)
	if err == nil && len(data) > sessionLimit {
		err = errors.New("trace too large")
	}
	if err == nil {
		err = writeState(s.dir, fmt.Sprintf("trace-%020d.json", at.UnixNano()), data)
	}
	if err != nil {
		c.notify("Trace not saved: " + err.Error())
	}
}
func printTrace(dir string, out io.Writer) error {
	paths, err := tracePaths(dir)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return errors.New("no saved traces; start or resume with --trace")
	}
	for _, path := range paths {
		v, err := privatejson.Read[diagnostic](path, sessionLimit)
		if err != nil {
			return err
		}
		if err = json.NewEncoder(out).Encode(v); err != nil {
			return err
		}
	}
	return nil
}
func (chat *Chat) Trace() (string, error) {
	if chat.c == nil || chat.c.session == nil {
		return "", errors.New("no saved session")
	}
	paths, err := tracePaths(chat.c.session.dir)
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", errors.New("no saved traces; start or resume with --trace")
	}
	v, err := privatejson.Read[diagnostic](paths[len(paths)-1], sessionLimit)
	if err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	if len(b) > 128<<10 {
		b = append(b[:128<<10], []byte("\n[preview truncated; use manager harness trace]")...)
	}
	return fmt.Sprintf("Latest trace · %d saved attempts\n%s", len(paths), display(string(b))), nil
}
func (c *conversation) notify(text string) {
	if c.report != nil {
		c.report(Update{Activity: display(text)})
	} else {
		fmt.Fprintln(os.Stderr, display(text))
	}
}
