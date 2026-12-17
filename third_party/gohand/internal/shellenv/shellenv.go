// Package shellenv ports freehand/runtime/shellenv.py: the environment bash commands get (shell_environment_policy).
package shellenv

import (
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// CoreEnv is the variable set kept by inherit="core".
var CoreEnv = map[string]bool{"HOME": true, "LANG": true, "LC_ALL": true, "LC_CTYPE": true, "LOGNAME": true, "PATH": true,
	"SHELL": true, "TERM": true, "TMPDIR": true, "USER": true, "TZ": true, "FREEHAND_HOME": true, "FREEHAND_SESSION": true}

// DefaultEnvExcludes are applied when ignore_default_excludes is exactly false.
var DefaultEnvExcludes = []string{"*KEY*", "*SECRET*", "*TOKEN*"}

// iterate mimics `for x in (value or [])`: list elements, string characters, dict keys. A truthy non-iterable raises
// TypeError in Python (returned as an error).
func iterate(v any) ([]any, error) {
	if !pyx.Truthy(v) {
		return nil, nil
	}
	switch x := v.(type) {
	case []any:
		return x, nil
	case string:
		var out []any
		for _, r := range pyx.DecodeCodePoints(x) {
			out = append(out, string(r))
		}
		return out, nil
	case *jsonx.Object:
		var out []any
		for _, k := range x.Keys() {
			out = append(out, k)
		}
		return out, nil
	}
	return nil, &pyx.Error{Type: "TypeError", Msg: "object is not iterable"}
}

func patterns(v any) ([]string, error) {
	items, err := iterate(v)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, pyx.Upper(s))
		}
	}
	return out, nil
}

func anyMatch(name string, pats []string) (bool, error) {
	up := pyx.Upper(name)
	for _, p := range pats {
		ok, err := FnMatchCase(up, p)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// FilterEnv is shellenv.filter_env. policy is the decoded shell_environment_policy (any JSON value). The error stands
// for an uncaught Python exception on malformed policies.
func FilterEnv(env map[string]string, policy any) (map[string]string, error) {
	cp := func(m map[string]string) map[string]string {
		o := make(map[string]string, len(m))
		for k, v := range m {
			o[k] = v
		}
		return o
	}
	pol, ok := policy.(*jsonx.Object)
	if !ok || pol.Len() == 0 {
		return cp(env), nil
	}
	get := func(k string) any { v, _ := pol.Get(k); return v }
	inherit := "all"
	if v := get("inherit"); pyx.Truthy(v) {
		inherit = pyx.Str(v)
	}
	var out map[string]string
	switch lower(inherit) {
	case "none":
		out = map[string]string{}
	case "core":
		out = map[string]string{}
		for k, v := range env {
			if CoreEnv[k] {
				out[k] = v
			}
		}
	default:
		out = cp(env)
	}
	var excludes []string
	if v, present := pol.Get("ignore_default_excludes"); present {
		if b, isBool := v.(bool); isBool && !b {
			for _, p := range DefaultEnvExcludes {
				excludes = append(excludes, p)
			}
		}
	}
	ex, err := patterns(get("exclude"))
	if err != nil {
		return nil, err
	}
	excludes = append(excludes, ex...)
	// default patterns are already upper case
	if len(excludes) > 0 {
		pats := make([]string, len(excludes))
		for i, p := range excludes {
			pats[i] = pyx.Upper(p)
		}
		next := map[string]string{}
		for k, v := range out {
			m, err := anyMatch(k, pats)
			if err != nil {
				return nil, err
			}
			if !m {
				next[k] = v
			}
		}
		out = next
	}
	only, err := patterns(get("include_only"))
	if err != nil {
		return nil, err
	}
	if len(only) > 0 {
		next := map[string]string{}
		for k, v := range out {
			m, err := anyMatch(k, only)
			if err != nil {
				return nil, err
			}
			if m {
				next[k] = v
			}
		}
		out = next
	}
	if sv := get("set"); pyx.Truthy(sv) {
		so, isObj := sv.(*jsonx.Object)
		if !isObj {
			return nil, &pyx.Error{Type: "AttributeError", Msg: "object has no attribute 'items'"}
		}
		so.Each(func(k string, v any) bool {
			if v != nil {
				out[k] = pyx.Str(v)
			}
			return true
		})
	}
	return out, nil
}

func lower(s string) string { return pyx.Lower(s) }
