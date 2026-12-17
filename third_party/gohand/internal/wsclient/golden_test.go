package wsclient

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
)

// wsclient._mask golden vectors: maskBytes is the Go form of both of Python's masking paths.
func TestGoldenMask(t *testing.T) {
	n := 0
	for _, c := range golden.Load(t, "wsclient") {
		if c.Fn != "mask" {
			t.Errorf("unknown golden fn %q", c.Fn)
			continue
		}
		data, _ := base64.StdEncoding.DecodeString(c.Args[0].(string))
		mask, _ := base64.StdEncoding.DecodeString(c.Args[1].(string))
		want, _ := base64.StdEncoding.DecodeString(c.Want.(string))
		if got := maskBytes(data, mask); !bytes.Equal(got, want) {
			t.Errorf("%s: mask differs", c.Name)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no golden cases")
	}
}
