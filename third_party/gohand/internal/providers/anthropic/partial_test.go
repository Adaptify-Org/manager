package anthropic

import (
	"os"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// TestPartialJSON compares partialJSON with jiter.from_json(partial_mode=True) (parity/gen_decode_fixtures.py).
func TestPartialJSON(t *testing.T) {
	raw, err := os.ReadFile("testdata/partial.json")
	if err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, c := range jsonx.MustUnmarshal(string(raw)).([]any) {
		o := c.(*jsonx.Object)
		in, _ := o.Get("in")
		got, gerr := partialJSON(in.(string))
		if want, ok := o.Get("ok"); ok {
			if gerr != nil {
				t.Errorf("%q: unexpected error %v", in, gerr)
				bad++
			} else if s, _ := jsonx.Dumps(got); s != want.(string) {
				t.Errorf("%q: got %s want %s", in, s, want)
				bad++
			}
		} else if gerr == nil {
			t.Errorf("%q: expected an error, got %v", in, got)
			bad++
		}
		if bad > 25 {
			t.Fatal("too many failures")
		}
	}
}
