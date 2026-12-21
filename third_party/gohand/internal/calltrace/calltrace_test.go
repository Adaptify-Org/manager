package calltrace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func enc(v any) string { return jsonx.MustMarshal(v, jsonx.NoASCII) }

func runSession(t *testing.T, name string, ops []any, clock []any) *jsonx.Object {
	i := 0
	Now = func() float64 { f := clock[i].(float64); i++; return f }
	dir := filepath.Join(t.TempDir(), "tr")
	tr, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		o := op.(*jsonx.Object)
		get := func(k string) any { v, _ := o.Get(k); return v }
		switch get("op") {
		case "request":
			var cp []int
			if l, ok := get("cache_points").([]any); ok {
				for _, c := range l {
					cp = append(cp, int(c.(int64)))
				}
			}
			if _, err := tr.Request(get("body").(*jsonx.Object), get("key").(string), get("turn").(int64), cp); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		case "response":
			f, _ := get("fields").(*jsonx.Object)
			if err := tr.Response(get("n").(int64), get("ok").(bool), f); err != nil {
				t.Fatal(err)
			}
		case "note":
			var np *int64
			if n, ok := get("n").(int64); ok {
				np = &n
			}
			f, _ := get("fields").(*jsonx.Object)
			if err := tr.Note(np, get("kind").(string), f); err != nil {
				t.Fatal(err)
			}
		case "edit":
			if err := tr.Edit(get("turn").(int64), get("when").(string), get("old").([]any), get("new").([]any)); err != nil {
				t.Fatal(err)
			}
		case "reopen":
			if tr, err = New(dir); err != nil {
				t.Fatal(err)
			}
		case "corrupt":
			f, _ := os.OpenFile(filepath.Join(dir, get("file").(string)), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o666)
			f.WriteString(get("text").(string))
			f.Close()
		}
	}
	read := func(p string) any {
		b, err := os.ReadFile(filepath.Join(dir, p))
		if err != nil {
			return nil
		}
		return string(b)
	}
	rd := NewReader(dir)
	bodies, checks, outputs, nresp := jsonx.NewObject(), jsonx.NewObject(), jsonx.NewObject(), jsonx.NewObject()
	for n := int64(1); n <= tr.N+1; n++ {
		if _, ok := rd.Requests[n]; !ok {
			continue
		}
		k := jsonx.FloatRepr(0, false)
		_ = k
		key := itoa(n)
		bodies.Set(key, rd.Body(n))
		checks.Set(key, rd.Check(n))
		if out, ok := rd.Output(n); ok {
			outputs.Set(key, out)
		} else {
			outputs.Set(key, nil)
		}
	}
	for n, l := range rd.Responses {
		nresp.Set(itoa(n), int64(len(l)))
	}
	last := make([]any, len(tr.last))
	for i, h := range tr.last {
		last[i] = h
	}
	return jsonx.Obj("blobs", read("blobs.jsonl"), "requests", read("requests.jsonl"),
		"reader", jsonx.Obj("bodies", bodies, "checks", checks, "outputs", outputs, "n_edits", int64(len(rd.Edits)),
			"n_notes", int64(len(rd.Notes)), "n_responses", sortedObj(nresp)),
		"n", tr.N, "last", last)
}

func itoa(n int64) string { return jsonx.MustMarshal(n, jsonx.Default) }

func sortedObj(o *jsonx.Object) *jsonx.Object {
	keys := o.Keys()
	// numeric order, like Python's sorted(int keys)
	for i := range keys {
		for j := i + 1; j < len(keys); j++ {
			if len(keys[j]) < len(keys[i]) || (len(keys[j]) == len(keys[i]) && keys[j] < keys[i]) {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	n := jsonx.NewObject()
	for _, k := range keys {
		v, _ := o.Get(k)
		n.Set(k, v)
	}
	return n
}

func TestGolden(t *testing.T) {
	counts := map[string]int{}
	for _, c := range golden.Load(t, "calltrace") {
		counts[c.Fn]++
		switch c.Fn {
		case "trace_dir":
			if got := TraceDir(c.Args[0].(string)); got != c.Want.(string) {
				t.Errorf("%s: got %q want %q", c.Name, got, c.Want)
			}
		case "mark_cache_points":
			var pts []int
			if l, ok := c.Args[1].([]any); ok {
				for _, p := range l {
					pts = append(pts, int(p.(int64)))
				}
			}
			if g := enc(MarkCachePoints(c.Args[0].([]any), pts)); g != enc(c.Want) {
				t.Errorf("%s: got %.300s want %.300s", c.Name, g, enc(c.Want))
			}
		case "session":
			got := runSession(t, c.Name, c.Args[0].([]any), c.Args[1].([]any))
			want := golden.Obj(c.Want)
			for _, k := range []string{"blobs", "requests"} {
				g, _ := got.Get(k)
				w, _ := want.Get(k)
				if g != w {
					t.Errorf("%s %s:\n got %.600v\nwant %.600v", c.Name, k, g, w)
				}
			}
			for _, k := range []string{"reader", "n", "last"} {
				g, _ := got.Get(k)
				w, _ := want.Get(k)
				if enc(g) != enc(w) {
					t.Errorf("%s %s:\n got %.600s\nwant %.600s", c.Name, k, enc(g), enc(w))
				}
			}
		}
	}
	t.Logf("checked %v", counts)
}

// calltrace._json: json.dumps(v, ensure_ascii=False, separators=(",", ":")), key order kept (compared with the
// string Python produces for the same value).
func TestCompactIsPythonJSON(t *testing.T) {
	v := jsonx.Obj("b", int64(1), "a", []any{"é😀", jsonx.Obj("z", nil, "y", 1.5)}, "u", " \"\\\n")
	want := "{\"b\":1,\"a\":[\"é😀\",{\"z\":null,\"y\":1.5}],\"u\":\" \\\"\\\\\\n\"}"
	if got := compact(v); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}
