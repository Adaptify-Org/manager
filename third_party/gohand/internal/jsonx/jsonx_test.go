package jsonx_test

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	. "github.com/SARTHAK2511/GoHand/internal/jsonx"
)

var modes = map[string]Options{
	"default":        Default,
	"noascii":        NoASCII,
	"noascii_sorted": NoASCIISorted,
	"indent1":        Indent1,
	"indent1_ascii":  Indent1ASCII,
	"compact":        Compact,
}

func TestGoldenDumps(t *testing.T) {
	n := 0
	for _, c := range golden.Load(t, "jsonx") {
		if c.Fn != "dumps_all" {
			continue
		}
		want := golden.Obj(c.Want)
		for mode, opt := range modes {
			w, _ := want.Get(mode)
			if w == nil {
				continue // Python cannot encode a lone surrogate to UTF-8 here
			}
			exp := w.(string)
			got, err := Marshal(c.Args[0], opt)
			if err != nil {
				t.Fatalf("%s/%s: %v", c.Name, mode, err)
			}
			if mode == "indent1" || mode == "indent1_ascii" {
				got += "\n"
			}
			if got != exp {
				t.Fatalf("%s/%s:\n got %q\nwant %q", c.Name, mode, got, exp)
			}
			n++
		}
	}
	if n < 8000 {
		t.Fatalf("only %d vectors checked", n)
	}
}

func TestGoldenLoads(t *testing.T) {
	for _, c := range golden.Load(t, "jsonx") {
		if c.Fn != "loads" {
			continue
		}
		want := golden.Obj(c.Want)
		v, err := Unmarshal(c.Args[0].(string))
		if ok, has := want.Get("ok"); has {
			if err != nil {
				t.Fatalf("%s: unexpected error %v", c.Name, err)
			}
			got, err := Dumps(v)
			if err != nil || got != ok.(string) {
				t.Fatalf("%s: got %q (%v) want %q", c.Name, got, err, ok)
			}
		} else if err == nil {
			t.Fatalf("%s: expected an error, got %v", c.Name, v)
		}
	}
}

func TestGoldenFloatRepr(t *testing.T) {
	for _, c := range golden.Load(t, "jsonx") {
		if c.Fn != "float_repr" {
			continue
		}
		b, _ := strconv.ParseUint(c.Args[0].(string), 16, 64)
		f := math.Float64frombits(b)
		want := golden.Obj(c.Want)
		r, _ := want.Get("repr")
		j, _ := want.Get("json")
		if got := FloatRepr(f, false); got != r.(string) {
			t.Fatalf("%s: repr %q want %q", c.Name, got, r)
		}
		if got := FloatRepr(f, true); got != j.(string) {
			t.Fatalf("%s: json %q want %q", c.Name, got, j)
		}
	}
}

func TestOrderAndTypes(t *testing.T) {
	v := MustUnmarshal(`{"z":1,"a":2.0,"m":[10,1e2,12345678901234567890],"z":3}`)
	o := v.(*Object)
	if k := o.Keys(); len(k) != 3 || k[0] != "z" || k[1] != "a" || k[2] != "m" {
		t.Fatalf("keys %v", k)
	}
	if z, _ := o.Get("z"); z != int64(3) {
		t.Fatalf("duplicate key: last value wins, got %v", z)
	}
	if a, _ := o.Get("a"); a != 2.0 {
		t.Fatalf("a=%T", a)
	}
	m, _ := o.Get("m")
	l := m.([]any)
	if l[0] != int64(10) || l[1] != 100.0 {
		t.Fatalf("%T %T", l[0], l[1])
	}
	if b, ok := l[2].(*big.Int); !ok || b.String() != "12345678901234567890" {
		t.Fatalf("big %T", l[2])
	}
	got, _ := Dumps(v)
	if got != `{"z": 3, "a": 2.0, "m": [10, 100.0, 12345678901234567890]}` {
		t.Fatal(got)
	}
}

func TestObjectOps(t *testing.T) {
	o := Obj("a", 1, "b", 2)
	o.Set("a", 9)
	o.Delete("a")
	o.Set("a", 3)
	if k := o.Keys(); k[0] != "b" || k[1] != "a" {
		t.Fatalf("%v", k)
	}
}

func TestSpecificEncodings(t *testing.T) {
	cases := []struct {
		v    any
		o    Options
		want string
	}{
		{"\u2028\u2029", NoASCII, "\"\u2028\u2029\""},
		{"\u2028", Default, `"\u2028"`},
		{"<>&'\x7f", NoASCII, "\"<>&'\x7f\""},
		{"\x7f", Default, `"\u007f"`},
		{"😀", Default, `"\ud83d\ude00"`},
		{"\x1f", NoASCII, `"\u001f"`},
		{[]any{}, Indent1, "[]"},
		{Obj(), Indent1, "{}"},
		{Obj("a", []any{int64(1), Obj()}), Indent1, "{\n \"a\": [\n  1,\n  {}\n ]\n}"},
		{Obj("b", 1, "a", 2), Compact, `{"b":1,"a":2}`},
		{Obj("b", 1, "a", 2), NoASCIISorted, `{"a": 2, "b": 1}`},
		{math.Inf(-1), Default, "-Infinity"},
		{1e16, Default, "1e+16"},
		{1e-5, Default, "1e-05"},
		{float64(100), Default, "100.0"},
		{map[string]any{"b": 1, "a": 2}, Default, `{"a": 2, "b": 1}`},
	}
	for _, c := range cases {
		got, err := Marshal(c.v, c.o)
		if err != nil || got != c.want {
			t.Errorf("%v: got %q (%v) want %q", c.v, got, err, c.want)
		}
	}
}

func TestLoneSurrogateRoundTrip(t *testing.T) {
	v := MustUnmarshal(`"a\ud800b"`)
	if got, _ := Dumps(v); got != `"a\ud800b"` {
		t.Fatal(got)
	}
	v = MustUnmarshal(`"\ud83d\ude00"`)
	if v != "😀" {
		t.Fatalf("%q", v)
	}
}

func TestBOMBytes(t *testing.T) {
	if _, err := UnmarshalBytes([]byte("\xef\xbb\xbf[1]")); err != nil {
		t.Fatal(err)
	}
	if _, err := Unmarshal("\ufeff[1]"); err == nil {
		t.Fatal("str BOM must fail")
	}
	if _, err := UnmarshalBytes([]byte("\xff")); err == nil {
		t.Fatal("invalid utf-8")
	}
}

func TestUnsupported(t *testing.T) {
	if _, err := Dumps(struct{}{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestTooDeep(t *testing.T) {
	deep := strings.Repeat("[", 100000) + strings.Repeat("]", 100000)
	if _, err := Unmarshal(deep); err == nil {
		t.Fatal("expected recursion error")
	}
}
