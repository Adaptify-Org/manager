package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Cause says why a run failed, beside its unchanged code. Reason is one
// fixed word from the small set its code allows. Path places a mismatch
// with names from the request's own schema alone, Tool names a granted
// Manager tool, and Account names the approved account a check was for.
// Nothing in a cause quotes or derives from the model's text, a tool's
// output, a prompt or a credential.
// Satisfies: F1.7.
type Cause struct {
	Reason  string `json:"reason"`
	Path    string `json:"path,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Account string `json:"account,omitempty"`
}

// Text writes the cause as words for a line of text output. A path that
// is not plain is quoted, so no schema name can break the line.
func (c *Cause) Text() string {
	if c == nil {
		return ""
	}
	text := " cause=" + c.Reason
	if c.Path != "" {
		path := c.Path
		if quoted := strconv.Quote(path); quoted[1:len(quoted)-1] != path || strings.ContainsAny(path, " =") {
			path = quoted
		}
		text += " path=" + path
	}
	if c.Tool != "" {
		text += " tool=" + c.Tool
	}
	if c.Account != "" {
		text += " account=" + c.Account
	}
	return text
}

// failure is a safe error code with its cause. Error returns the code
// alone, so every caller that reads the code reads it unchanged. call is
// the key of a failed tool call, never shown.
type failure struct {
	code  string
	cause Cause
	call  string
}

func (f *failure) Error() string { return f.code }

func fail(code, reason string) error { return &failure{code: code, cause: Cause{Reason: reason}} }

// Fail returns a safe error code with a fixed reason word beside it, for
// a refusal Manager decides outside this package. Its Error is the code.
func Fail(code, reason string) error { return fail(code, reason) }

// toolFailed names the granted tool whose call failed and keys that call.
// The runtime adds the word Manager's tool server recorded for the call.
func toolFailed(tool, call string) error {
	return &failure{"tool_failed", Cause{Tool: "manager." + tool}, call}
}

// FailedCall returns the key of the failed tool call a run's error names,
// or "" when it names none.
func FailedCall(err error) string {
	var f *failure
	if !errors.As(err, &f) {
		return ""
	}
	return f.call
}

// CallKeys returns the keys of a call of tool, a Manager tool's full name,
// that both its engine and Manager's tool server know. One is the engine's
// own call id, where the engine sends it to the server, as the Claude CLI
// does. Docker Agent sends none, so the other is the call's tool and
// arguments. The server records a failure under each key the call has, and
// the driver names the failed call by the key its engine allows, so a word
// never passes from one call to another.
func CallKeys(tool, id string, arguments []byte) []string {
	return slices.DeleteFunc([]string{callID(id), callArgs(tool, arguments)}, func(k string) bool { return k == "" })
}

func callID(id string) string {
	if id == "" {
		return ""
	}
	return "id:" + id
}

// callArgs keys a call by its tool and arguments in one form: an object
// without its null members, as Docker Agent sends them, with sorted keys.
// Arguments are model text, so the key is their digest. Arguments that are
// not an object give no key.
func callArgs(tool string, arguments []byte) string {
	if len(bytes.TrimSpace(arguments)) == 0 {
		arguments = []byte("{}")
	}
	var args map[string]any
	if json.Unmarshal(arguments, &args) != nil || args == nil {
		return ""
	}
	maps.DeleteFunc(args, func(_ string, v any) bool { return v == nil })
	form, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte(tool+"\x00"), form...))
	return "args:" + hex.EncodeToString(sum[:])
}

// CauseOf returns the cause a run's error carries, or nil.
func CauseOf(err error) *Cause {
	var f *failure
	if !errors.As(err, &f) {
		return nil
	}
	c := f.cause
	return &c
}

// A path longer than this is left out and the reason stays: a path is a
// pointer for a person, and a long one would grow every saved record. Eight
// levels of 64-byte names fit.
const maxPath = 512

// mismatch says where a JSON answer breaks the request's schema. It walks
// the schema, not the answer: each step of the path is a property name the
// schema declares, a position it declares in prefixItems, or * for any
// other array item or property. A name in the answer alone is model text
// and never appears.
func mismatch(schema *jsonschema.Resolved, value any) error {
	d := diagnosis{resolved: map[*jsonschema.Schema]*jsonschema.Resolved{schema.Schema(): schema}, patterns: map[string]*regexp.Regexp{}}
	c, ok := d.walk(schema.Schema(), value, "")
	if !ok {
		c = Cause{Reason: "value"}
	}
	if c.Path == "" {
		c.Path = "/"
	}
	if len(c.Path) > maxPath {
		c.Path = ""
	}
	return &failure{code: "invalid_result", cause: c}
}

type diagnosis struct {
	resolved map[*jsonschema.Schema]*jsonschema.Resolved
	patterns map[string]*regexp.Regexp
}

// resolve prepares one part of the schema to check a value alone, once.
// A part that cannot be checked alone gives nil.
func (d diagnosis) resolve(s *jsonschema.Schema) *jsonschema.Resolved {
	r, seen := d.resolved[s]
	if !seen {
		r, _ = s.Resolve(nil)
		d.resolved[s] = r
	}
	return r
}

// walk returns the first failure in a fixed order: the type, a missing
// required property, a property the schema forbids, then each declared
// property by name, each item, and allOf. What none of these explains is
// a value its place does not allow.
func (d diagnosis) walk(s *jsonschema.Schema, value any, path string) (Cause, bool) {
	if s == nil {
		return Cause{}, false
	}
	at := func(reason, path string) (Cause, bool) { return Cause{Reason: reason, Path: path}, true }
	r := d.resolve(s)
	if r == nil {
		return at("value", path)
	}
	if r.Validate(value) == nil {
		return Cause{}, false
	}
	if !typed(value, append(slices.Clip(s.Types), s.Type)) {
		return at("type", path)
	}
	switch v := value.(type) {
	case map[string]any:
		for _, name := range s.Required {
			if _, ok := v[name]; !ok {
				return at("missing", path+"/"+step(name))
			}
		}
		var extra []string
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if _, named := s.Properties[key]; !named && !d.patterned(s, key) {
				extra = append(extra, key)
			}
		}
		if len(extra) > 0 && reflect.DeepEqual(s.AdditionalProperties, &jsonschema.Schema{Not: &jsonschema.Schema{}}) {
			return at("unexpected", path)
		}
		for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
			if child, ok := v[name]; ok {
				if c, failed := d.walk(s.Properties[name], child, path+"/"+step(name)); failed {
					return c, true
				}
			}
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			for _, pattern := range slices.Sorted(maps.Keys(s.PatternProperties)) {
				if d.matches(pattern, key) {
					if c, failed := d.walk(s.PatternProperties[pattern], v[key], path+"/*"); failed {
						return c, true
					}
				}
			}
		}
		for _, key := range extra {
			if c, failed := d.walk(s.AdditionalProperties, v[key], path+"/*"); failed {
				return c, true
			}
		}
	case []any:
		for i, child := range v {
			item, place := s.Items, path+"/*"
			if i < len(s.PrefixItems) {
				item, place = s.PrefixItems[i], path+"/"+strconv.Itoa(i)
			}
			if c, failed := d.walk(item, child, place); failed {
				return c, true
			}
		}
	}
	for _, part := range s.AllOf {
		if c, failed := d.walk(part, value, path); failed {
			return c, true
		}
	}
	return at("value", path)
}

// patterned reports whether a key matches one of the schema's
// patternProperties. A pattern that does not compile matches nothing.
func (d diagnosis) patterned(s *jsonschema.Schema, key string) bool {
	for pattern := range s.PatternProperties {
		if d.matches(pattern, key) {
			return true
		}
	}
	return false
}

func (d diagnosis) matches(pattern, key string) bool {
	re, seen := d.patterns[pattern]
	if !seen {
		re, _ = regexp.Compile(pattern)
		d.patterns[pattern] = re
	}
	return re != nil && re.MatchString(key)
}

// typed reports whether a decoded JSON value has one of the types. No type
// allows any value, and an integer is a number with no fraction.
func typed(value any, types []string) bool {
	types = slices.DeleteFunc(types, func(t string) bool { return t == "" })
	if len(types) == 0 {
		return true
	}
	var kind string
	switch v := value.(type) {
	case nil:
		kind = "null"
	case bool:
		kind = "boolean"
	case string:
		kind = "string"
	case []any:
		kind = "array"
	case map[string]any:
		kind = "object"
	case float64:
		if v == math.Trunc(v) && slices.Contains(types, "integer") {
			return true
		}
		kind = "number"
	}
	return slices.Contains(types, kind)
}

// step writes one property name as a JSON Pointer step.
func step(name string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(name)
}
