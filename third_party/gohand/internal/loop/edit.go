package loop

import (
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// A request may be dropped or replaced with assistant prose, never forged.
// Preserve authentic calls and pair results with their own batch, not merely
// their ID: providers can reuse the same ID in subsequent responses.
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
	results := map[any]map[string]*jsonx.Object{}
	var group map[string]*jsonx.Object
	for _, item := range old {
		m := item.(*jsonx.Object)
		if calls, ok := get(m, "tool_calls").([]any); ok && len(calls) > 0 {
			group = make(map[string]*jsonx.Object, len(calls))
			results[item] = group
		} else if get(m, "role") == "tool" && group != nil {
			group[str(get(m, "tool_call_id"))] = m
		}
		key := jsonx.MustMarshal(item, jsonx.NoASCIISorted)
		existing[key] = append(existing[key], item)
	}
	var pending map[string]*jsonx.Object
	for i, v := range next {
		m := v.(*jsonx.Object)
		role, _ := get(m, "role").(string)
		if role != "tool" && len(pending) > 0 {
			return nil, false
		}
		if role == "assistant" && m.Len() == 2 {
			if text, ok := get(m, "content").(string); ok && strings.TrimSpace(text) != "" {
				key := jsonx.MustMarshal(v, jsonx.NoASCIISorted)
				if found := existing[key]; len(found) > 0 {
					next[i] = found[0]
					existing[key] = found[1:]
				}
				continue
			}
		}
		key := jsonx.MustMarshal(v, jsonx.NoASCIISorted)
		matches := existing[key]
		if role == "tool" {
			id, hasID := get(m, "tool_call_id").(string)
			prior := pending[id]
			if !hasID || prior == nil {
				return nil, false
			}
			if key == jsonx.MustMarshal(prior, jsonx.NoASCIISorted) {
				next[i] = prior
			} else {
				text, ok := get(m, "content").(string)
				original, isText := get(prior, "content").(string)
				if !ok || !isText || m.Len() != 3 || strings.TrimSpace(text) == "" {
					return nil, false
				}
				label := "[agent summary]\n"
				if strings.Contains(original, text) {
					label = "[excerpt]\n"
				}
				m.Set("content", label+text)
			}
			delete(pending, id)
			continue
		}
		if len(matches) == 0 {
			return nil, false
		}
		next[i] = matches[0]
		existing[key] = matches[1:]
		switch role {
		case "assistant":
			calls, _ := get(m, "tool_calls").([]any)
			pending = results[next[i]]
			if len(calls) != len(pending) {
				return nil, false
			}
		case "user":
		default:
			return nil, false
		}
	}
	return next, len(pending) == 0
}
