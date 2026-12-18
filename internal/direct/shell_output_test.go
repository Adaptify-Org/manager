package direct

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// Verifies: S2.7.6. A long build must not hide the error that ended it.
func TestLiveShellFailureTail(t *testing.T) {
	t.Chdir(t.TempDir())
	_, calls := testEngine(t, func(n int, body string) string {
		if n == 1 {
			return batch(`printf 'build started\n'; head -c 100000 /dev/zero | tr '\000' x; printf '\nlast error %d\n' 147 >&2; exit 7`)
		}
		var req struct {
			Messages []struct {
				Role    string
				Content string
			}
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Error(err)
			return doneReply
		}
		for _, m := range req.Messages {
			if m.Role != "tool" {
				continue
			}
			for _, want := range []string{"exit=7", "build started", "[output truncated]", "last error 147"} {
				if !strings.Contains(m.Content, want) {
					t.Errorf("missing %q in %d-byte shell observation", want, len(m.Content))
				}
			}
			return doneReply
		}
		t.Error("no tool observation")
		return doneReply
	})
	if err := Run([]string{"--shell", "--ephemeral", "-p", "run build"}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected provider calls: %d", calls.Load())
	}
}

// Verifies: S2.7.6. Preview boundaries must not depend on pipe read sizes.
func TestShellOutputBoundaries(t *testing.T) {
	const limit = 64 << 10
	data := strings.Repeat("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ\n", 5000)
	for _, size := range []int{0, 1, limit - 1, limit, limit + 1, limit + 1023, len(data)} {
		for _, step := range []int{1, 37, 16383, 32768, limit + 1, len(data)} {
			var out shellOutput
			raw := []byte(data[:size])
			for pos := 0; pos < size; pos += step {
				chunk := raw[pos:min(pos+step, size)]
				n, err := out.Write(chunk)
				if err != nil || n != len(chunk) {
					t.Fatal(n, err)
				}
			}
			got := out.preview()
			if len(got) > limit || len(out.data) > limit {
				t.Fatalf("oversized result: %d / %d", len(got), len(out.data))
			}
			if size <= limit {
				if got != data[:size] {
					t.Fatalf("short output changed: %d / %d", size, step)
				}
				continue
			}
			prefix, rest, found := strings.Cut(got, "\n[output truncated] ")
			count, suffix, ok := strings.Cut(rest, " bytes omitted\n")
			if !found || !ok || len(prefix) < 32000 || len(suffix) < 32000 || !strings.HasPrefix(data[:size], prefix) || !strings.HasSuffix(data[:size], suffix) || count != fmt.Sprint(size-len(prefix)-len(suffix)) {
				t.Fatalf("wrong excerpt: size %d chunk %d head %d tail %d omitted %q", size, step, len(prefix), len(suffix), count)
			}
		}
	}
}

// Verifies: S2.7.6.
func TestShellOutputRuneBoundaries(t *testing.T) {
	raw := "a" + strings.Repeat("🗺界", 15000) + "end"
	var out shellOutput
	for _, b := range []byte(raw) {
		out.Write([]byte{b})
	}
	got := out.preview()
	if !utf8.ValidString(got) || strings.ContainsAny(got, "�?") || !strings.HasSuffix(got, "🗺界end") {
		t.Fatal("cut a rune")
	}
}

// Verifies: S2.7.6. The child must be allowed to finish after output overflows.
func TestLiveShellDrainsLargeOutput(t *testing.T) {
	dir := t.TempDir()
	got, err := localCommand(t.Context(), dir, "", `set -e; head -c 4194304 /dev/zero | tr '\000' x; printf done > receipt; printf 'last line' >&2`)
	if err != nil || !strings.HasPrefix(got, "exit=0\n") || !strings.HasSuffix(got, "last line") {
		t.Fatalf("output not drained: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "receipt"))
	if err != nil || string(data) != "done" {
		t.Fatal("command did not finish", err)
	}
}

// Verifies: S2.7.6. A replacement must not expand an already full observation.
func TestShellOutputBinaryBudget(t *testing.T) {
	for _, size := range []int{shellOutputLimit / 2, shellOutputLimit/2 + 1, shellOutputLimit * 2} {
		var out shellOutput
		out.Write([]byte(strings.Repeat("\xffa", size)))
		got := out.preview()
		if !utf8.ValidString(got) || len(got) > shellOutputLimit || !strings.HasSuffix(got, "a") {
			t.Fatalf("%d raw bytes produced %d preview bytes, valid UTF-8: %t", 2*size, len(got), utf8.ValidString(got))
		}
	}
}
