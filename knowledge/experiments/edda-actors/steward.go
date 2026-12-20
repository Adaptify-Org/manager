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

// Only the changed passages, never the reader queries or score key, are
// available to this deterministic local Actor. It may return an empty index.
func steward(ctx context.Context, in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(in, 65537))
	if err != nil {
		return err
	}
	if len(data) > 65536 || !json.Valid(data) {
		return errors.New("expected a bounded change snapshot")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return err
	}
	edda := os.Getenv("EDDA_DIR")
	if edda == "" {
		edda = "../edda-public"
	}
	lib, err := filepath.Abs(filepath.Join(edda, "tools/verification"))
	if err != nil {
		return err
	}
	worker, err := filepath.Abs(filepath.Join(desk, "steward.mjs"))
	if err != nil {
		return err
	}
	roles := map[string]string{"reader": "Prepare the environment", "steward": "Connect observations to changed test code"}
	result, err := delegate(ctx, "Index the supplied changes", []string{"steward"}, roles, func(ctx context.Context, role, q string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, node, "--permission", "--allow-fs-read="+lib, "--allow-fs-read="+worker, worker, filepath.Join(lib, "workspace.js"))
		cmd.Stdin = bytes.NewReader(data)
		return cmd
	})
	if err != nil {
		return err
	}
	if !json.Valid([]byte(result["steward"])) {
		return errors.New("invalid index")
	}
	_, err = fmt.Fprintln(out, result["steward"])
	return err
}
