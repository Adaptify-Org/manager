package loop

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/hooks"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// TestInteractiveGolden checks _per_million, src_hash, hooks.py and providers.convert against the oracle's vectors
// (parity/gen_interactive.py).
func TestInteractiveGolden(t *testing.T) {
	cases := golden.Load(t, "interactive")
	counts := map[string]int{}
	home := t.TempDir()
	t.Setenv("FREEHAND_HOME", home)
	for _, c := range cases {
		var got any
		a := c.Args
		switch c.Fn {
		case "per_million":
			got = pm(toF(a[0]), toF(a[1]), toF(a[2]), toF(a[3]))
		case "src_hash":
			dir := t.TempDir()
			for _, f := range a[0].([]any) {
				pair := f.([]any)
				p := filepath.Join(dir, pair[0].(string))
				if err := os.MkdirAll(filepath.Dir(p), 0o777); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(pair[1].(string)), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(dir, "emptydir"), 0o777); err != nil {
				t.Fatal(err)
			}
			got = srcHash(dir)
		case "hooks_configured":
			if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(a[0].(string)), 0o666); err != nil {
				t.Fatal(err)
			}
			list := []any{}
			for _, s := range hooks.Configured(a[1].(string)) {
				list = append(list, []any{s.Command, s.TimeoutS})
			}
			got = list
		case "hooks_run_event":
			if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(a[0].(string)), 0o666); err != nil {
				t.Fatal(err)
			}
			work := t.TempDir()
			res, ok := hooks.RunEvent(a[1].(string), golden.Obj(a[2]), work, a[3].(bool))
			var r, stdin any
			if ok {
				r = res
			}
			if b, err := os.ReadFile(filepath.Join(work, "stdin.json")); err == nil {
				stdin = string(b)
			}
			o := jsonx.Obj("result", r, "stdin", stdin)
			if want := golden.Obj(c.Want); want.Len() == 3 {
				var trail any
				if b, err := os.ReadFile(filepath.Join(work, "trail")); err == nil {
					trail = string(b)
				}
				o.Set("trail", trail)
			}
			got = o
		case "convert":
			out, ok := Convert(a[0].([]any), a[1].(string), a[2].(string))
			if !ok {
				out = nil
			}
			if out == nil {
				got = nil
			} else {
				got = out
			}
		default:
			t.Fatalf("unknown fn %s", c.Fn)
		}
		counts[c.Fn]++
		if g, w := enc(got), enc(c.Want); g != w {
			t.Errorf("%s %s:\n got %.400s\nwant %.400s", c.Fn, c.Name, g, w)
			counts["_fail"]++
			if counts["_fail"] > 12 {
				t.Fatal("too many failures")
			}
		}
	}
	t.Log(fmt.Sprint(counts))
}
