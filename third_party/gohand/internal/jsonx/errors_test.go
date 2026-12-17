package jsonx

import (
	"os"
	"testing"
)

// TestDecodeErrorMessages compares PyDecodeError with json.loads' JSONDecodeError text (parity/gen_decode_fixtures.py).
func TestDecodeErrorMessages(t *testing.T) {
	raw, err := os.ReadFile("testdata/errors.json")
	if err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, c := range MustUnmarshal(string(raw)).([]any) {
		o := c.(*Object)
		in, _ := o.Get("in")
		msg, _ := o.Get("msg")
		_, gerr := Unmarshal(in.(string))
		if gerr == nil {
			t.Errorf("%q: expected an error", in)
			bad++
		} else if got := PyDecodeError(gerr, in.(string)).Error(); got != msg.(string) {
			t.Errorf("%q: got %q want %q", in, got, msg)
			bad++
		}
		if bad > 25 {
			t.Fatal("too many failures")
		}
	}
}
