package loop

import (
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Only the prefix from earlier turns is editable. The current prompt and
// later calls/results are never taken from the shell's working file. As in
// Manager's classic loop, an edit can remove/reorder history and supply
// assistant summaries, but cannot create user requests, grants or tool data.
func prior(items []any, request any) int {
	for i, v := range items {
		if v == request {
			return i
		}
	}
	return 0
}

func checkedEdit(raw string, old []any) ([]any, bool) {
	decoded, err := jsonx.Unmarshal(raw)
	if err != nil {
		return nil, false
	}
	next, msg := itemsOf(decoded)
	if msg != "" {
		return nil, false
	}
	if d, ok := decoded.(*jsonx.Object); ok {
		if note, ok := get(d, "note").(string); ok && strings.TrimSpace(note) != "" {
			next = append([]any{obj("role", "assistant", "content", note)}, next...)
		}
	}
	// Retain original objects, even if an editor reformats/reorders JSON keys.
	existing := map[string][]any{}
	// A shorter observation must be a verbatim excerpt of the paired result.
	// Do not infer identity when the provider recycled an ID across turns.
	results := map[string]*jsonx.Object{}
	for _, item := range old {
		m := item.(*jsonx.Object)
		if get(m, "role") == "tool" {
			id := str(get(m, "tool_call_id"))
			if _, dup := results[id]; dup {
				results[id] = nil
			} else {
				results[id] = m
			}
		}
		key := jsonx.MustMarshal(item, jsonx.NoASCIISorted)
		existing[key] = append(existing[key], item)
	}
	pending := map[string]bool{}
	for i, v := range next {
		m := v.(*jsonx.Object)
		role, _ := get(m, "role").(string)
		if role != "tool" && len(pending) > 0 {
			return nil, false
		}
		if role == "assistant" && m.Len() == 2 {
			if text, ok := get(m, "content").(string); ok && strings.TrimSpace(text) != "" {
				continue
			}
		}
		key := jsonx.MustMarshal(v, jsonx.NoASCIISorted)
		matches := existing[key]
		if len(matches) == 0 && role == "tool" && m.Len() == 3 {
			id, hasID := get(m, "tool_call_id").(string)
			excerpt, isText := get(m, "content").(string)
			if prior := results[id]; hasID && isText && prior != nil && pending[id] {
				original, ok := get(prior, "content").(string)
				if ok && len(excerpt) < len(original) && strings.Contains(original, excerpt) {
					originalKey := jsonx.MustMarshal(prior, jsonx.NoASCIISorted)
					if len(existing[originalKey]) == 0 {
						return nil, false
					}
					delete(existing, originalKey)
					m.Set("content", "[excerpt]\n"+excerpt)
					delete(pending, id)
					continue
				}
			}
		}
		if len(matches) == 0 {
			return nil, false
		}
		next[i] = matches[0]
		existing[key] = matches[1:]
		switch role {
		case "assistant":
			calls, _ := get(m, "tool_calls").([]any)
			for _, c := range calls {
				id := str(get(c.(*jsonx.Object), "id"))
				if pending[id] {
					return nil, false
				}
				pending[id] = true
			}
		case "tool":
			id := str(get(m, "tool_call_id"))
			if !pending[id] {
				return nil, false
			}
			delete(pending, id)
		case "user":
		default:
			return nil, false
		}
	}
	return next, len(pending) == 0
}
