// Package jsonx is ordered JSON with Python json semantics: object key order is preserved, ints and floats stay
// distinct (ints are int64 or *big.Int), floats print with Python's repr, and the encoders reproduce every
// json.dumps mode the Freehand runtime uses. It exists because encoding/json sorts or randomises keys, merges
// ints into float64, and escapes U+2028/U+2029 and <>&.
//
// Value model (what Unmarshal returns and Marshal accepts):
//
//	nil, bool, string, int64 (any Go int type is accepted on encode), *big.Int (ints beyond int64),
//	float64, []any, *Object (ordered); map[string]any is accepted on encode with keys in sorted order.
//
// Strings are Go strings. A lone UTF-16 surrogate (legal in a Python str) is held as its 3-byte WTF-8 form
// (ED A0..BF xx); ensure_ascii=True output turns it back into \udXXX like Python does.
package jsonx

// Object is a JSON object that keeps insertion order, like a Python dict.
// Setting an existing key keeps its position; deleting and re-adding moves it to the end.
type Object struct {
	keys []string
	vals map[string]any
}

// NewObject returns an empty ordered object.
func NewObject() *Object { return &Object{vals: map[string]any{}} }

// Len is the number of keys.
func (o *Object) Len() int { return len(o.keys) }

// Keys returns the keys in order (a copy).
func (o *Object) Keys() []string { return append([]string(nil), o.keys...) }

// Get returns the value and whether the key exists.
func (o *Object) Get(k string) (any, bool) { v, ok := o.vals[k]; return v, ok }

// Set stores a value; an existing key keeps its position.
func (o *Object) Set(k string, v any) *Object {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
	return o
}

// Delete removes a key.
func (o *Object) Delete(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, kk := range o.keys {
		if kk == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// Each calls f for every pair in order; stop by returning false.
func (o *Object) Each(f func(k string, v any) bool) {
	for _, k := range o.keys {
		if !f(k, o.vals[k]) {
			return
		}
	}
}

// Obj builds an Object from alternating key, value arguments.
func Obj(kv ...any) *Object {
	o := NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}
