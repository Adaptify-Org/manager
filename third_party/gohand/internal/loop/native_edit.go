package loop

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/compaction"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// A projection is a capability for this command's prefix only. The shell
// never supplies native items, signatures, roles, tool arguments or IDs.
// A ref names the first source of a group, not an arbitrary archive lookup.
type nativeGroup struct {
	items   []any
	preview string
	before  int // number of protected inputs preceding this group
}

type nativeProjection struct {
	refs      map[string]nativeGroup
	protected []any
}

func (h *Host) archiveInput(item any) {
	h.archive = append(h.archive, item)
	if !h.NativeEdit {
		return
	}
	h.log.index(h.archive)
	if h.protectedInputs == nil {
		h.protectedInputs = map[string]bool{}
	}
	h.protectedInputs[h.log.refs[item]] = true
}

// Keep adjacent reasoning/assistant blocks with their calls and every result.
// Validate IDs within the batch, since later batches can reuse the same IDs.
func nativeGroups(items []any) ([][]any, bool) {
	var groups [][]any
	for i := 0; i < len(items); {
		start := i
		pending := map[string]bool{}
		for {
			m, ok := asObj(items[i])
			if !ok {
				return nil, false
			}
			calls, results := compaction.CallsAndResults(m)
			if len(pending) > 0 && len(results) == 0 && len(calls) == 0 && get(m, "type") != "reasoning" && get(m, "role") != "assistant" {
				return nil, false
			}
			for _, v := range calls {
				id, ok := v.(string)
				if !ok || id == "" || pending[id] {
					return nil, false
				}
				pending[id] = true
			}
			for _, v := range results {
				id, ok := v.(string)
				if !ok || !pending[id] {
					return nil, false
				}
				delete(pending, id)
			}
			i++
			if i == len(items) {
				if len(pending) != 0 || get(m, "type") == "reasoning" {
					return nil, false
				}
				break
			}
			next, _ := asObj(items[i])
			if len(pending) > 0 || get(m, "type") == "reasoning" {
				continue
			}
			if get(m, "role") == "assistant" && (get(next, "type") == "function_call" || get(next, "type") == "reasoning" || get(next, "role") == "assistant") {
				continue
			}
			break
		}
		groups = append(groups, items[start:i])
	}
	return groups, true
}

func nativePreview(group []any) string {
	var parts []string
	add := func(kind string, v any) {
		text, _ := v.(string)
		if len(text) > 512 {
			text = text[:512]
			for !utf8.ValidString(text) {
				text = text[:len(text)-1]
			}
			text += "…"
		}
		if text != "" {
			parts = append(parts, kind+": "+text)
		}
	}
	for _, item := range group {
		m, _ := asObj(item)
		switch get(m, "type") {
		case "function_call":
			add("tool", get(m, "name"))
		case "function_call_output":
			add("result", get(m, "output"))
		case "reasoning":
			continue
		default:
			role, _ := get(m, "role").(string)
			add(role, compaction.Text(get(m, "content")))
			blocks, _ := get(m, "content").([]any)
			for _, block := range blocks {
				b, _ := asObj(block)
				switch get(b, "type") {
				case "tool_use":
					add("tool", get(b, "name"))
				case "tool_result":
					add("result", get(b, "content"))
				}
			}
		}
	}
	if len(parts) == 0 {
		return "[native content]"
	}
	return strings.Join(parts, "\n")
}

func (h *Host) nativeFile() (string, *nativeProjection) {
	groups, ok := nativeGroups(h.projection)
	if !ok {
		return "", nil
	}
	h.log.index(h.archive)
	projection := &nativeProjection{refs: map[string]nativeGroup{}}
	refs := projection.refs
	rows := make([]any, 0, len(groups))
	for i, group := range groups {
		id := h.log.refs[group[0]]
		if h.protectedInputs[id] {
			projection.protected = append(projection.protected, group...)
			continue
		}
		if _, used := refs[id]; id == "" || used {
			id = fmt.Sprintf("local-%d", i+1)
		}
		preview := nativePreview(group)
		refs[id] = nativeGroup{group, preview, len(projection.protected)}
		rows = append(rows, obj("ref", id, "preview", preview))
	}
	return jsonx.MustMarshal(obj("items", rows), jsonx.Compact), projection
}

// Only assistant prose can be inserted. Even for Messages, never turn agent
// text into a system instruction or a new request from the human.
func (projection *nativeProjection) apply(protocol, raw string) ([]any, bool) {
	if projection == nil || !utf8.ValidString(raw) {
		return nil, false
	}
	data, err := jsonx.Unmarshal(raw)
	if err != nil {
		return nil, false
	}
	rows, msg := itemsOf(data)
	if msg != "" {
		return nil, false
	}
	next := []any{}
	remaining := 65536
	insert := func(v any) bool {
		text, ok := v.(string)
		remaining -= len(text)
		if !ok || strings.TrimSpace(text) == "" || remaining < 0 || strings.ContainsRune(text, 0) {
			return false
		}
		text = "[assistant working note]\n" + text
		if protocol == RESPONSES {
			next = append(next, obj("type", "message", "role", "assistant", "content", []any{obj("type", "output_text", "text", text)}))
		} else {
			next = append(next, obj("role", "assistant", "content", []any{obj("type", "text", "text", text)}))
		}
		return true
	}
	if root, ok := asObj(data); ok {
		for _, key := range root.Keys() {
			if key != "items" && (key != "note" || !insert(get(root, key))) {
				return nil, false
			}
		}
	}
	seen := map[string]bool{}
	delivered := 0
	for _, row := range rows {
		m, _ := asObj(row)
		if text, ok := m.Get("text"); ok {
			if m.Len() != 1 || !insert(text) {
				return nil, false
			}
			continue
		}
		ref, ok := get(m, "ref").(string)
		group, found := projection.refs[ref]
		if !ok || !found || seen[ref] {
			return nil, false
		}
		fields, items := 1, group.items
		if preview, ok := m.Get("preview"); ok {
			if fields++; preview != group.preview {
				return nil, false
			}
		}
		if stub, ok := m.Get("trim"); ok {
			text, ok := stub.(string)
			if fields++; !ok || !strings.HasPrefix(text, "[trimmed]") || len(text) > 240 || strings.ContainsAny(text, "\n\x00") {
				return nil, false
			}
			items = stubResults(items, text)
		}
		if m.Len() != fields {
			return nil, false
		}
		seen[ref] = true
		// Keep the relative positions of current requests for simple deletions
		// and formatting edits. Reordering cannot reorder the human inputs.
		if group.before > delivered {
			next = append(next, projection.protected[delivered:group.before]...)
			delivered = group.before
		}
		next = append(next, items...)
	}
	return append(next, projection.protected[delivered:]...), true
}

// Keep what was run and replace only what came back. Originals stay in the
// archive, so copy every item that changes.
func stubResults(items []any, stub string) []any {
	clone := func(m *jsonx.Object, key string, v any) *jsonx.Object {
		c := obj()
		m.Each(func(k string, old any) bool {
			if k == key {
				old = v
			}
			c.Set(k, old)
			return true
		})
		return c
	}
	longer := func(v any) bool {
		text, ok := v.(string)
		return !ok || len(text) > len(stub)
	}
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
		m, _ := asObj(item)
		if get(m, "type") == "function_call_output" {
			if longer(get(m, "output")) {
				out[i] = clone(m, "output", stub)
			}
			continue
		}
		blocks, _ := get(m, "content").([]any)
		var content []any
		for j, block := range blocks {
			if b, _ := asObj(block); get(b, "type") == "tool_result" && longer(get(b, "content")) {
				if content == nil {
					content = append([]any(nil), blocks...)
				}
				content[j] = clone(b, "content", stub)
			}
		}
		if content != nil {
			out[i] = clone(m, "content", content)
		}
	}
	return out
}
