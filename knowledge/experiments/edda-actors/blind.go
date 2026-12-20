package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

var corpus = []string{
	"knowledge/decisions/lazy-swarm.md",
	"knowledge/decisions/needs.md",
	"knowledge/decisions/handoff.md",
	experiments + "commitments.md",
	experiments + "realtime.md",
	experiments + "discovery.md",
	experiments + "manager-board.md",
	experiments + "README.md",
	"knowledge/experiments/working-context/README.md",
	"knowledge/experiments/working-context/session-recovery.md",
	"knowledge/experiments/working-context/terminal-comparison.md",
	"knowledge/experiments/partner-adaptation/pager.md",
	"knowledge/experiments/partner-adaptation/longitudinal.md",
	"knowledge/experiments/partner-intent/README.md",
	"knowledge/experiments/goldfish/README.md",
	"knowledge/experiments/working-context/gohand.md",
}

func blind(output io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	edda := os.Getenv("EDDA_DIR")
	if edda == "" {
		edda = "../edda"
	}
	lib, err := filepath.Abs(filepath.Join(edda, "tools/verification"))
	if err != nil {
		return err
	}
	api := filepath.Join(lib, "workspace.js")
	if _, err = os.Stat(api); err != nil {
		return errors.New("Edda development workspace required")
	}
	script, err := filepath.Abs(filepath.Join(desk, "blind.mjs"))
	if err != nil {
		return err
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return err
	}
	swift, err := exec.LookPath("swiftc")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "desk-model-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	binary := filepath.Join(tmp, "embed")
	compile := exec.CommandContext(ctx, swift, "-O", filepath.Join(desk, "embed.swift"), "-o", binary)
	compile.Stderr = os.Stderr
	if err = compile.Run(); err != nil {
		return err
	}
	data, err := records(corpus)
	if err != nil {
		return err
	}
	run := func(mode string) *exec.Cmd {
		entry := script
		if mode == "rank" {
			entry = filepath.Join(filepath.Dir(script), "rank.mjs")
		}
		cmd := exec.CommandContext(ctx, node, "--permission", "--allow-fs-read="+lib, "--allow-fs-read="+entry, entry, api, mode)
		cmd.Stderr = os.Stderr
		cmd.Env = []string{"HOME=" + tmp}
		return cmd
	}
	prep := run("prepare")
	prep.Stdin = bytes.NewReader(data)
	out, err := prep.Output()
	if err != nil {
		return err
	}
	var trial struct {
		Input json.RawMessage
		Key   json.RawMessage
	}
	if err = json.Unmarshal(out, &trial); err != nil {
		return err
	}
	ranks, err := delegate(ctx, "Rank the supplied passages", []string{"lexical", "semantic"}, map[string]string{"reader": "Compare two independent rankings", "lexical": "Find passages using Edda", "semantic": "Compare sentence vectors on device"}, func(ctx context.Context, role, q string) *exec.Cmd {
		var cmd *exec.Cmd
		if role == "semantic" {
			cmd = exec.CommandContext(ctx, binary)
		} else {
			cmd = run("rank")
		}
		cmd.Stdin = bytes.NewReader(trial.Input)
		return cmd
	})
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]json.RawMessage{"key": trial.Key, "lexical": json.RawMessage(ranks["lexical"]), "semantic": json.RawMessage(ranks["semantic"])})
	if err != nil {
		return fmt.Errorf("invalid ranking: %w", err)
	}
	score := run("score")
	score.Stdin = bytes.NewReader(payload)
	score.Stdout = output
	return score.Run()
}
