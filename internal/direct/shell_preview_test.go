package direct

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPreviewLimits(t *testing.T) {
	for _, raw := range []string{"", "abc\n", strings.Repeat("tiny repeat\n", 300), strings.Repeat("\xff\x00", 60000), strings.Repeat("long line\n", 29000), "first\n" + strings.Repeat("界🌳", 4000) + "\nerror: bad path\n" + strings.Repeat("ᚠx", 17000) + "last"} {
		var baseline shellOutput
		baseline.Write([]byte(raw))
		var want string
		for _, step := range []int{1, 37, 8192, len(raw) + 1} {
			var out compactOutput
			for p := 0; p < len(raw); p += step {
				chunk := raw[p:min(len(raw), p+step)]
				n, err := out.Write([]byte(chunk))
				if err != nil || n != len(chunk) {
					t.Fatal("short write")
				}
			}
			got := out.preview()
			if len(out.raw) > previewCap || len(got) > shellOutputLimit || !utf8.ValidString(got) {
				t.Fatal("invalid preview")
			}
			if step == 1 {
				want = got
			} else if want != got {
				t.Fatal("changed with pipe read size")
			}
			if (len(raw) <= 16384 || len(raw) > previewCap || !utf8.ValidString(raw)) && got != baseline.preview() {
				t.Fatal("fallback changed")
			}
			if strings.HasPrefix(raw, "first") && (!strings.Contains(got, "error: bad path") || !strings.HasSuffix(got, "last")) {
				t.Fatal("lost diagnostic")
			}
		}
	}
	if got := string(foldLines([]byte(strings.Repeat("identical line\n", 50) + "end"))); got != "identical line\n[previous line repeated 49 more times]\nend" {
		t.Fatal(got)
	}
}
