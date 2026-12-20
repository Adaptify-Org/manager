package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"manager/agent"
	"manager/runtime"
)

// Two list-only Manager clients, each with a scripted local Edda reader.
// No message path, LLM or installed registry. Starting points are test inputs,
// not evidence of voluntary interest selection by a reasoning model.
func TestSharedInterests(t *testing.T) {
	if os.Getenv("EDDA_DESK_TEST") != "1" {
		t.Skip("requires trusted Edda development workspace")
	}
	t.Chdir("../../..")
	const (
		profile   = "internal/driver/native.go"
		direct    = "internal/direct/claude.go"
		control   = "internal/direct/history_test.go"
		preflight = "knowledge/experiments/goldfish/bash-context-opus-preflight.md"
		finding   = "knowledge/experiments/goldfish/claude-profile-observation.md"
		interest  = "knowledge/actors/steward.md"
	)
	paths := []string{profile, direct, control, preflight, finding, interest}
	data, err := records(paths)
	if err != nil {
		t.Fatal(err)
	}
	var docs map[string]string
	if err := json.Unmarshal(data, &docs); err != nil {
		t.Fatal(err)
	}
	note := docs[interest]
	digest := func(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
	delete(docs, interest)
	without, err := json.Marshal(docs)
	if err != nil {
		t.Fatal(err)
	}
	edda := os.Getenv("EDDA_DIR")
	if edda == "" {
		edda = "../edda-public"
	}
	lib, err := filepath.Abs(filepath.Join(edda, "tools/verification"))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := filepath.Abs(filepath.Join(desk, "interests.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.MkdirTemp(t.TempDir(), "desk-")
	if err != nil {
		t.Fatal(err)
	}
	host, err := runtime.Open(home, "/unused")
	if err != nil {
		t.Fatal(err)
	}
	actors := team(map[string]string{"driver": "Check profile selection", "review": "Check review readiness"})
	for _, a := range actors.Actors {
		a.Agent.MCP["manager"] = []string{"list"}
	}
	rev, err := host.Apply(agent.Compose{Version: 1, Team: actors}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []struct {
		name   string
		starts []string
	}{{"driver", []string{profile, direct, control}}, {"review", []string{preflight, control}}} {
		partner, err := host.AttachPartner(t.Context(), client.name, rev, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer partner.Close()
		if _, err := partner.Call(t.Context(), "list", `{}`); err != nil {
			t.Fatal(err)
		}
		for _, snap := range []struct {
			label string
			data  []byte
		}{{"withheld", without}, {"shared", data}} {
			args := append([]string{"--permission", "--allow-fs-read=" + lib, "--allow-fs-read=" + worker, worker, filepath.Join(lib, "workspace.js")}, client.starts...)
			cmd := exec.CommandContext(t.Context(), node, args...)
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home}
			cmd.Stdin = bytes.NewReader(snap.data)
			cmd.Stderr = os.Stderr
			raw, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var rows []struct {
				Source, Revision string
				Notes            []struct {
					ID, Revision, Markdown string
					Distance               int
				}
			}
			if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != len(client.starts) {
				t.Fatalf("invalid results: %s", raw)
			}
			for i, r := range rows {
				if r.Source != client.starts[i] || r.Revision != digest(docs[r.Source]) {
					t.Fatal("wrong source", r)
				}
				want := snap.label == "shared" && r.Source != control
				if want {
					if len(r.Notes) != 1 || r.Notes[0].ID != interest || r.Notes[0].Distance != 1 {
						t.Fatal("unexpected interest", r.Source)
					}
					if got := r.Notes[0]; got.Markdown != note || got.Revision != digest(note) {
						t.Fatal("wrong note or revision", r.Source)
					}
				} else if len(r.Notes) != 0 {
					t.Fatal("unexpected discovery", r)
				}
				t.Logf("%s %s: %s → %d linked Actor notes", client.name, snap.label, r.Source, len(r.Notes))
			}
		}
	}
}
