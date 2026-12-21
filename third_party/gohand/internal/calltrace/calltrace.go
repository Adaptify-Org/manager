// Package calltrace ports freehand/runtime/calltrace.py: a lossless record of every model request and outcome,
// kept in blobs.jsonl (content-addressed values) and requests.jsonl (request/response/edit/note lines). The
// files must match Python's byte for byte, so all JSON goes through jsonx.
package calltrace

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/textutil"
)

// Hole is where the item list sits in a stored frame.
const Hole = "<items>"

// Now is time.time(); tests replace it.
var Now = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func ts() float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(Now(), 'f', 3, 64), 64) // round(x, 3)
	return f
}

func pureParts(p string) (abs bool, parts []string) {
	abs = strings.HasPrefix(p, "/")
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			parts = append(parts, c)
		}
	}
	return
}

func join(abs bool, parts []string) string {
	s := strings.Join(parts, "/")
	if abs {
		return "/" + s
	}
	if s == "" {
		return "."
	}
	return s
}

// TraceDir is trace_dir(root) with pathlib's lexical normalisation.
func TraceDir(root string) string {
	abs, parts := pureParts(root)
	name, parent := "", []string{}
	if len(parts) > 0 {
		name, parent = parts[len(parts)-1], parts[:len(parts)-1]
	}
	pname := ""
	if len(parent) > 0 {
		pname = parent[len(parent)-1]
	}
	if pname == "sessions" {
		gp := parent[:len(parent)-1]
		return join(abs, append(append([]string{}, gp...), "trace", name))
	}
	return join(abs, append(append([]string{}, parent...), "."+name+".trace"))
}

func compact(v any) string { return jsonx.MustMarshal(v, jsonx.Compact) }

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// MarkCachePoints is mark_cache_points: items with a cache breakpoint on the last content block of each item in
// points; the input is not changed.
func MarkCachePoints(items []any, points []int) []any {
	if len(points) == 0 {
		return items
	}
	out := append([]any(nil), items...)
	for _, i := range points {
		if i < 0 {
			i += len(out)
		}
		item := out[i].(*jsonx.Object)
		c, _ := item.Get("content")
		content := append([]any(nil), c.([]any)...)
		last := copyObj(content[len(content)-1].(*jsonx.Object))
		last.Set("cache_control", jsonx.Obj("type", "ephemeral"))
		content[len(content)-1] = last
		ni := copyObj(item)
		ni.Set("content", content)
		out[i] = ni
	}
	return out
}

func copyObj(o *jsonx.Object) *jsonx.Object {
	n := jsonx.NewObject()
	o.Each(func(k string, v any) bool { n.Set(k, v); return true })
	return n
}

// Trace writes the record. Not safe for concurrent use (nor is the Python).
type Trace struct {
	Dir            string
	blobs, request string
	seen           map[string]bool
	N              int64
	last           []string
}

// New opens (and resumes) the trace in dir.
func New(dir string) (*Trace, error) {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return nil, err
	}
	t := &Trace{Dir: dir, blobs: filepath.Join(dir, "blobs.jsonl"), request: filepath.Join(dir, "requests.jsonl"),
		seen: map[string]bool{}}
	if f, err := os.Open(t.blobs); err == nil {
		defer f.Close()
		eachLine(f, func(line string) {
			if strings.HasPrefix(line, `{"h":"`) && len(line) >= 70 {
				t.seen[line[6:70]] = true
			}
		})
	}
	for _, rec := range lines(t.request) {
		if k, _ := rec.Get("kind"); k == "request" {
			n, _ := rec.Get("n")
			keep, _ := rec.Get("keep")
			add, _ := rec.Get("add")
			t.N, _ = n.(int64)
			kk, _ := keep.(int64)
			if int(kk) < len(t.last) {
				t.last = t.last[:kk]
			}
			for _, a := range add.([]any) {
				t.last = append(t.last, a.(string))
			}
		}
	}
	return t, nil
}

func eachLine(f io.Reader, fn func(string)) {
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			fn(strings.TrimSuffix(line, "\n"))
		}
		if err != nil {
			return
		}
	}
}

// lines is _lines(): the JSON objects of a file, skipping lines that do not parse (a write cut by a crash).
func lines(path string) []*jsonx.Object {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []*jsonx.Object
	eachLine(f, func(line string) {
		v, err := jsonx.Unmarshal(line)
		if err != nil {
			return
		}
		if o, ok := v.(*jsonx.Object); ok {
			out = append(out, o)
		}
	})
	return out
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(text)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// Put stores a value once and returns its sha256 key.
func (t *Trace) Put(v any) (string, error) {
	text := compact(v)
	h := sha(text)
	if !t.seen[h] {
		if err := appendFile(t.blobs, `{"h":"`+h+`","v":`+text+"}\n"); err != nil {
			return "", err
		}
		t.seen[h] = true
	}
	return h, nil
}

func (t *Trace) putAll(items []any) ([]string, error) {
	hs := make([]string, 0, len(items))
	for _, it := range items {
		h, err := t.Put(it)
		if err != nil {
			return nil, err
		}
		hs = append(hs, h)
	}
	return hs, nil
}

func strs(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// Request records a request about to be sent and returns its number. body is the request object, key the item
// list's key in it.
func (t *Trace) Request(body *jsonx.Object, key string, turn int64, cachePoints []int) (int64, error) {
	v, _ := body.Get(key)
	items, _ := v.([]any)
	hs, err := t.putAll(items)
	if err != nil {
		return 0, err
	}
	keep := 0
	for keep < len(hs) && keep < len(t.last) && hs[keep] == t.last[keep] {
		keep++
	}
	sent := body
	if len(cachePoints) > 0 {
		sent = copyObj(body)
		sent.Set(key, MarkCachePoints(items, cachePoints))
	}
	raw := jsonx.MustMarshal(sent, jsonx.Default)
	t.N++
	frameObj := jsonx.NewObject()
	body.Each(func(k string, x any) bool {
		if k == key {
			x = Hole
		}
		frameObj.Set(k, x)
		return true
	})
	now := ts()
	frame, err := t.Put(frameObj)
	if err != nil {
		return 0, err
	}
	rec := jsonx.Obj("n", t.N, "kind", "request", "ts", now, "turn", turn, "frame", frame, "key", key,
		"keep", int64(keep), "add", strs(hs[keep:]), "items", int64(len(hs)), "sha", sha(raw), "bytes", int64(len(raw)))
	if len(cachePoints) > 0 {
		cp := make([]any, len(cachePoints))
		for i, c := range cachePoints {
			cp[i] = int64(c)
		}
		rec.Set("cache_points", cp)
	}
	if err := t.write(rec); err != nil {
		return 0, err
	}
	t.last = hs
	return t.N, nil
}

// Response records the outcome of request n; fields are the extra keys in order (an "output" list is stored as
// hashes). fields may be nil.
func (t *Trace) Response(n int64, ok bool, fields *jsonx.Object) error {
	if fields == nil {
		fields = jsonx.NewObject()
	}
	if out, has := fields.Get("output"); has {
		if l, isList := out.([]any); isList {
			hs, err := t.putAll(l)
			if err != nil {
				return err
			}
			fields = copyObj(fields)
			fields.Set("output", strs(hs))
		}
	}
	rec := jsonx.Obj("n", n, "kind", "response", "ts", ts(), "ok", ok)
	fields.Each(func(k string, v any) bool { rec.Set(k, v); return true })
	return t.write(rec)
}

// Note records something else about request n (nil n: null).
func (t *Trace) Note(n *int64, kind string, fields *jsonx.Object) error {
	var nv any
	if n != nil {
		nv = *n
	}
	rec := jsonx.Obj("n", nv, "kind", kind, "ts", ts())
	if fields != nil {
		fields.Each(func(k string, v any) bool { rec.Set(k, v); return true })
	}
	return t.write(rec)
}

// Edit records a context edit.
func (t *Trace) Edit(turn int64, when string, old, new []any) error {
	before, err := t.putAll(old)
	if err != nil {
		return err
	}
	after, err := t.putAll(new)
	if err != nil {
		return err
	}
	inB, inA := map[string]bool{}, map[string]bool{}
	for _, h := range before {
		inB[h] = true
	}
	for _, h := range after {
		inA[h] = true
	}
	removed, added := []any{}, []any{}
	for _, h := range before {
		if !inA[h] {
			removed = append(removed, h)
		}
	}
	for _, h := range after {
		if !inB[h] {
			added = append(added, h)
		}
	}
	return t.write(jsonx.Obj("kind", "edit", "ts", ts(), "turn", turn, "when", when, "removed", removed,
		"added", added, "after", strs(after)))
}

func (t *Trace) write(rec *jsonx.Object) error { return appendFile(t.request, compact(rec)+"\n") }

// ---- reading ---- //

// Request is one request line with its rebuilt item-hash list.
type Request struct {
	Rec         *jsonx.Object
	N           int64
	Frame, Key  string
	List        []string
	CachePoints []int
	SHA         string
}

// Reader rebuilds what a run's model calls sent and received.
type Reader struct {
	Blobs     map[string]any
	Requests  map[int64]*Request
	Responses map[int64][]*jsonx.Object
	Edits     []*jsonx.Object
	Notes     []*jsonx.Object
}

// NewReader reads a trace directory.
func NewReader(dir string) *Reader {
	r := &Reader{Blobs: map[string]any{}, Requests: map[int64]*Request{}, Responses: map[int64][]*jsonx.Object{}}
	for _, rec := range lines(filepath.Join(dir, "blobs.jsonl")) {
		h, _ := rec.Get("h")
		v, _ := rec.Get("v")
		r.Blobs[h.(string)] = v
	}
	var last []string
	for _, rec := range lines(filepath.Join(dir, "requests.jsonl")) {
		kind, _ := rec.Get("kind")
		switch kind {
		case "request":
			keep, _ := rec.Get("keep")
			add, _ := rec.Get("add")
			kk := int(keep.(int64))
			if kk < len(last) {
				last = last[:kk]
			}
			last = append([]string(nil), last...)
			for _, a := range add.([]any) {
				last = append(last, a.(string))
			}
			n, _ := rec.Get("n")
			frame, _ := rec.Get("frame")
			key, _ := rec.Get("key")
			shaV, _ := rec.Get("sha")
			req := &Request{Rec: rec, N: n.(int64), Frame: frame.(string), Key: key.(string), List: last}
			req.SHA, _ = shaV.(string)
			if cp, ok := rec.Get("cache_points"); ok {
				for _, c := range cp.([]any) {
					req.CachePoints = append(req.CachePoints, int(c.(int64)))
				}
			}
			r.Requests[req.N] = req
		case "edit":
			r.Edits = append(r.Edits, rec)
		case "response":
			n, _ := rec.Get("n")
			r.Responses[n.(int64)] = append(r.Responses[n.(int64)], rec)
		default:
			r.Notes = append(r.Notes, rec)
		}
	}
	return r
}

// Body is request n exactly as it was sent.
func (r *Reader) Body(n int64) *jsonx.Object {
	req := r.Requests[n]
	frame := copyObj(r.Blobs[req.Frame].(*jsonx.Object))
	items := make([]any, len(req.List))
	for i, h := range req.List {
		items[i] = r.Blobs[h]
	}
	frame.Set(req.Key, MarkCachePoints(items, req.CachePoints))
	return frame
}

// Check reports whether the rebuilt body hashes to the recorded sha.
func (r *Reader) Check(n int64) bool {
	return sha(jsonx.MustMarshal(r.Body(n), jsonx.Default)) == r.Requests[n].SHA
}

// Output is the output items of the first ok response of request n, or nil.
func (r *Reader) Output(n int64) ([]any, bool) {
	for _, rec := range r.Responses[n] {
		ok, _ := rec.Get("ok")
		out, has := rec.Get("output")
		if l, isList := out.([]any); has && isList && textutil.Truthy(ok) {
			res := make([]any, len(l))
			for i, h := range l {
				res[i] = r.Blobs[h.(string)]
			}
			return res, true
		}
	}
	return nil, false
}
