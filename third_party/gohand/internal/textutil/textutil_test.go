package textutil

import (
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
)

func TestGolden(t *testing.T) {
	n := 0
	for _, c := range golden.Load(t, "textutil") {
		switch c.Fn {
		case "truncate_middle":
			path, _ := c.Args[2].(string)
			if got := TruncateMiddle(c.Args[0].(string), int(c.Args[1].(int64)), path); got != c.Want.(string) {
				t.Fatalf("%s: got %q want %q", c.Name, got, c.Want)
			}
		case "strip":
			if got := Strip(c.Args[0].(string)); got != c.Want.(string) {
				t.Fatalf("%s: got %q want %q", c.Name, got, c.Want)
			}
		case "title":
			if got := Title(c.Args[0].(string)); got != c.Want.(string) {
				t.Fatalf("%s: got %q want %q", c.Name, got, c.Want)
			}
		case "pystr":
			if got := Str(c.Args[0]); got != c.Want.(string) {
				t.Fatalf("%s: got %q want %q", c.Name, got, c.Want)
			}
		case "truthy":
			if got := Truthy(c.Args[0]); got != c.Want.(bool) {
				t.Fatalf("%s: got %v want %v", c.Name, got, c.Want)
			}
		default:
			t.Fatalf("unknown fn %s", c.Fn)
		}
		n++
	}
	if n < 1600 {
		t.Fatalf("only %d vectors", n)
	}
}
