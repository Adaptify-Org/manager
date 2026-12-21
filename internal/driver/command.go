package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
)

// maxOutput bounds an answer reader's or engine's reply, which Manager
// holds in memory, far above any task answer; past it the task fails with
// response_too_large.
const maxOutput = 2 << 20

type limitedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxOutput {
		b.overflow = true
		return 0, errors.New("response_too_large")
	}
	return b.buf.Write(p)
}

// The CortexOS answer reader runs without application or provider variables.
func (c connection) answer(ctx context.Context, lease *os.File, path string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "manager-answer-")
	if err != nil {
		return nil, errors.New("workspace_failed")
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, c.AnswerReader, path)
	cmd.Dir = dir
	// A second after its context ends, Manager closes the reader's pipes
	// so a child it left cannot hold the task.
	cmd.WaitDelay = time.Second
	cmd.Env = []string{"PATH=" + filepath.Dir(c.AnswerReader) + ":/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "TMPDIR=" + dir}
	var out limitedOutput
	cmd.Stdout, cmd.ExtraFiles = &out, []*os.File{lease}
	if err := cmd.Run(); err != nil || out.overflow {
		return nil, errors.New("driver_failed")
	}
	return out.buf.Bytes(), nil
}

func checkedResult(text string, schema *jsonschema.Resolved) (json.RawMessage, error) {
	if schema == nil {
		return json.Marshal(text)
	}
	value := json.RawMessage(text)
	var result any
	if json.Unmarshal(value, &result) != nil {
		return nil, fail("invalid_result", "not_json")
	}
	if schema.Validate(result) != nil {
		return nil, mismatch(schema, result)
	}
	return value, nil
}
