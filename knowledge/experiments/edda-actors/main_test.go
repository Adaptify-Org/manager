package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestQuestionBoundary(t *testing.T) {
	for _, q := range []string{"bad\nline", strings.Repeat("q", 257)} {
		if _, err := recap(t.Context(), q); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
}

func TestLocalDesk(t *testing.T) {
	if os.Getenv("EDDA_DESK_TEST") != "1" {
		t.Skip("requires the trusted Edda development workspace")
	}
	t.Chdir("../../..")
	text, err := recap(t.Context(), "changing focus")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"[map]", "[evidence]", "Changing focus does not cancel", "↩ commitments.md", "Event 3 · claude", "Event 6 · codex", "internal/board/focus_test.go @"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %s: %s", part, text)
		}
	}
	// Withhold one source. A reference is not permission to load it.
	saved := sources
	defer func() { sources = saved }()
	sources = sources[:len(sources)-1]
	text, err = recap(t.Context(), "changing focus")
	if err != nil || !strings.Contains(text, "No matching source reference") || strings.Contains(text, "internal/board/focus_test.go @") {
		t.Fatal(text, err)
	}
}

func TestBlindRanking(t *testing.T) {
	if os.Getenv("EDDA_BLIND_TEST") != "1" {
		t.Skip("requires trusted Edda and macOS English embeddings")
	}
	t.Chdir("../../..")
	var first, second bytes.Buffer
	for _, sink := range []*bytes.Buffer{&first, &second} {
		if err := blind(sink); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("rankings changed across runs")
	}
	var report struct {
		Rows []struct {
			Kind, Source                            string
			Targets, Edda, Local, Fusion, Agreement []string
		}
	}
	if err := json.Unmarshal(first.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range report.Rows {
		counts[r.Kind]++
		if r.Kind == "control" && len(r.Targets) != 0 {
			t.Fatal("control has a target")
		}
		for _, hits := range [][]string{r.Edda, r.Local, r.Fusion, r.Agreement} {
			if len(hits) > 3 || slices.Contains(hits, r.Source) {
				t.Fatal("unexpected candidate", hits)
			}
		}
	}
	if counts["control"] != 4 || counts["question"] != 12 || counts["link"] == 0 {
		t.Fatal(counts)
	}
}

func TestContribute(t *testing.T) {
	if os.Getenv("EDDA_DESK_TEST") != "1" {
		t.Skip("requires the trusted Edda development workspace")
	}
	t.Chdir("../../..")
	home := t.TempDir() + "/private"
	t.Setenv("NOTEBOOK_HOME", home)
	var a, b bytes.Buffer
	for _, dst := range []*bytes.Buffer{&a, &b} {
		if err := contribute(t.Context(), dst); err != nil {
			t.Fatal(err)
		}
	}
	if a.String() != b.String() {
		t.Fatal("unstable receipts")
	}
	entries, err := os.ReadDir(home + "/incoming")
	if err != nil || len(entries) != 2 {
		t.Fatal(err, len(entries))
	}
	for _, entry := range entries {
		blob, err := os.ReadFile(home + "/incoming/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		var note struct{ Origin, Markdown string }
		if err = json.Unmarshal(blob, &note); err != nil {
			t.Fatal(err)
		}
		var msg struct{ ID, Kind string }
		if err = json.Unmarshal([]byte(note.Markdown), &msg); err != nil {
			t.Fatal(err)
		}
		if msg.ID != "ownership" || (msg.Kind != "challenge" && msg.Kind != "refine") || !strings.Contains(note.Origin, "rule-based Actor") {
			t.Fatal(note)
		}
	}
}
