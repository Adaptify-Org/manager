package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"
)

// /models has no standard capacity field. Accept explicit context sizes for
// the exact model only, never output limits or experimental maximums.
type modelInfo struct {
	ID     string `json:"id"`
	Slug   string `json:"slug"`
	Window int64  `json:"context_window"`
	Length int64  `json:"context_length"`
}

func window(in io.Reader, model string, local bool) int64 {
	var list struct {
		Data   []modelInfo `json:"data"`
		Models []modelInfo `json:"models"`
	}
	b, err := io.ReadAll(io.LimitReader(in, 4<<20))
	if err != nil || json.Unmarshal(b, &list) != nil {
		return 0
	}
	entries := list.Data
	if local || list.Data == nil {
		entries = list.Models
	}
	for _, item := range entries {
		id := item.ID
		if local || list.Data == nil {
			id = item.Slug
		}
		if id != model {
			continue
		}
		if item.Window > 0 {
			return item.Window
		}
		if item.Length > 0 {
			return item.Length
		}
	}
	return 0
}

// CatalogWindow is opt-in. A file from another client is never authoritative.
func CatalogWindow(path, model string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n := window(f, model, true)
	if n == 0 {
		return 0, errors.New("no matching context window in model catalog")
	}
	return n, nil
}

func remoteWindow(ctx context.Context, client *http.Client, endpoint, key, model string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0
	}
	return window(res.Body, model, false)
}
