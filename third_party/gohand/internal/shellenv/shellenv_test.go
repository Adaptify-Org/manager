package shellenv

import (
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func toMap(o *jsonx.Object) map[string]string {
	m := map[string]string{}
	o.Each(func(k string, v any) bool { m[k] = v.(string); return true })
	return m
}

func isErr(want any) bool {
	o, ok := want.(*jsonx.Object)
	if !ok {
		return false
	}
	_, e := o.Get("error")
	return e
}

func TestGolden(t *testing.T) {
	n := 0
	for _, c := range golden.Load(t, "shellenv") {
		switch c.Fn {
		case "fnmatchcase":
			got, err := FnMatchCase(c.Args[0].(string), c.Args[1].(string))
			if isErr(c.Want) {
				if err == nil {
					t.Fatalf("%s: want error, got %v", c.Name, got)
				}
			} else if err != nil || got != c.Want.(bool) {
				t.Fatalf("%s: got %v,%v want %v", c.Name, got, err, c.Want)
			}
		case "filter_env":
			got, err := FilterEnv(toMap(c.Args[0].(*jsonx.Object)), c.Args[1])
			if isErr(c.Want) {
				if err == nil {
					t.Fatalf("%s: want error", c.Name)
				}
			} else {
				want := toMap(c.Want.(*jsonx.Object))
				if err != nil || len(got) != len(want) {
					t.Fatalf("%s: got %v,%v want %v", c.Name, got, err, want)
				}
				for k, v := range want {
					if g, ok := got[k]; !ok || g != v {
						t.Fatalf("%s: key %q got %q want %q", c.Name, k, g, v)
					}
				}
			}
		}
		n++
	}
	if n < 3500 {
		t.Fatalf("only %d vectors", n)
	}
}
