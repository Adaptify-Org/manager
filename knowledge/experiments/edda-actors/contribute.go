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
)

// The reader owns the private inbox. Responders can only return a proposal
// (or null); no responder receives a write capability or a peer's response.
func contribute(ctx context.Context, w io.Writer) error {
	if !filepath.IsAbs(os.Getenv("NOTEBOOK_HOME")) {
		return errors.New("set NOTEBOOK_HOME to a private absolute directory")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return err
	}
	worker, err := filepath.Abs(filepath.Join(desk, "contribute.mjs"))
	if err != nil {
		return err
	}
	notebook := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, node, append([]string{"knowledge/understanding/run.mjs"}, args...)...)
		cmd.Env = []string{"NOTEBOOK_HOME=" + os.Getenv("NOTEBOOK_HOME"), "EDDA_DIR=" + os.Getenv("EDDA_DIR")}
		cmd.Stderr = os.Stderr
		return cmd
	}
	packet, err := notebook("packet", "ownership").Output()
	if err != nil {
		return err
	}
	actors := []string{"contrast", "order"}
	replies, err := delegate(ctx, "Check the ownership interpretation", actors, map[string]string{
		"reader": "Collect possible contributions", "contrast": "Compare observed submission counts", "order": "Check ownership across request orders",
	}, func(ctx context.Context, role, q string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, node, "--permission", "--allow-fs-read="+worker, worker, role)
		cmd.Stdin = bytes.NewReader(packet)
		return cmd
	})
	if err != nil {
		return err
	}
	for _, name := range actors {
		reply := []byte(replies[name])
		if string(reply) == "null" {
			fmt.Fprintf(w, "%s: no contribution\n", name)
			continue
		}
		var header struct{ ID string }
		if json.Unmarshal(reply, &header) != nil || header.ID != "ownership" {
			return fmt.Errorf("%s: invalid reply", name)
		}
		cmd := notebook("submit", name+" (rule-based Actor)")
		cmd.Stdin = bytes.NewReader(reply)
		key, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Fprintf(w, "%s: %s", name, key)
	}
	return nil
}
