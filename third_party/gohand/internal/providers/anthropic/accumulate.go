package anthropic

import "github.com/SARTHAK2511/GoHand/internal/jsonx"

// accumulator assembles streamed events into the final message like the SDK's accumulate_event.
type accumulator struct {
	snap Obj
	bufs map[int64]string
}

func isToolBlock(b any) bool {
	return blockIs(b, "tool_use", "server_tool_use", "mcp_tool_use")
}

// accumulate applies one raw event. extra lists derived events the SDK also yields (text, thinking, ...), which
// the caller only counts as reply data.
func (s *accumulator) accumulate(e Obj) (extra []Obj, err error) {
	t, _ := get(e, "type").(string)
	if s.snap == nil {
		if t == "message_start" {
			m, ok := asObj(get(e, "message"))
			if !ok {
				return nil, &decodeError{"message_start without a message"}
			}
			snap := copyObj(m)
			if _, ok := snap.Get("content"); !ok {
				snap.Set("content", []any{})
			}
			if u, ok := asObj(get(snap, "usage")); ok {
				snap.Set("usage", copyObj(u))
			}
			s.snap = snap
		}
		return nil, nil
	}
	content := get(s.snap, "content").([]any)
	switch t {
	case "content_block_start":
		cb, ok := asObj(get(e, "content_block"))
		if !ok {
			return nil, &decodeError{"content_block_start without a block"}
		}
		s.snap.Set("content", append(content, orderBlock(copyObj(cb))))
		if isStr(get(cb, "type"), "fallback") {
			if m := get(get(cb, "to"), "model"); m != nil {
				s.snap.Set("model", m)
			}
		}
	case "content_block_delta":
		idx, _ := toInt(get(e, "index"))
		if idx < 0 || int(idx) >= len(content) {
			return nil, &decodeError{"list index out of range"}
		}
		blk := content[idx].(Obj)
		d := get(e, "delta")
		switch dt, _ := get(d, "type").(string); dt {
		case "text_delta":
			if isStr(get(blk, "type"), "text") {
				cur, _ := get(blk, "text").(string)
				add, _ := get(d, "text").(string)
				blk.Set("text", cur+add)
				extra = append(extra, jsonx.Obj("type", "text"))
			}
		case "input_json_delta":
			if isToolBlock(blk) {
				buf := s.bufs[idx]
				pj, _ := get(d, "partial_json").(string)
				buf += pj
				s.bufs[idx] = buf
				if buf != "" {
					v, perr := partialJSON(buf)
					if perr != nil {
						return nil, &ValueError{"Unable to parse tool parameter JSON from model. Please retry your request or adjust your prompt. Error: " + perr.Error() + ". JSON: " + buf}
					}
					blk.Set("input", v)
				}
				extra = append(extra, jsonx.Obj("type", "input_json"))
			}
		case "citations_delta":
			if isStr(get(blk, "type"), "text") {
				cit := get(d, "citation")
				if l, ok := get(blk, "citations").([]any); ok && len(l) > 0 {
					blk.Set("citations", append(l, cit))
				} else {
					blk.Set("citations", []any{cit})
				}
				extra = append(extra, jsonx.Obj("type", "citation"))
			}
		case "thinking_delta":
			if isStr(get(blk, "type"), "thinking") {
				cur, _ := get(blk, "thinking").(string)
				add, _ := get(d, "thinking").(string)
				blk.Set("thinking", cur+add)
				extra = append(extra, jsonx.Obj("type", "thinking"))
			}
		case "signature_delta":
			if isStr(get(blk, "type"), "thinking") {
				blk.Set("signature", get(d, "signature"))
				extra = append(extra, jsonx.Obj("type", "signature"))
			}
		case "compaction_delta":
			if isStr(get(blk, "type"), "compaction") {
				blk.Set("content", get(d, "content"))
				blk.Set("encrypted_content", get(d, "encrypted_content"))
				extra = append(extra, jsonx.Obj("type", "compaction"))
			}
		}
	case "message_delta":
		d := get(e, "delta")
		s.snap.Set("stop_reason", get(d, "stop_reason"))
		s.snap.Set("stop_sequence", get(d, "stop_sequence"))
		sd := get(d, "stop_details")
		if o, ok := asObj(sd); ok {
			sd = inOrder(o, stopDetailsFields)
		}
		s.snap.Set("stop_details", sd)
		if c := get(d, "container"); c != nil {
			s.snap.Set("container", c)
		}
		u, ok := asObj(get(s.snap, "usage"))
		if !ok {
			u = jsonx.NewObject()
			s.snap.Set("usage", u)
		}
		eu := get(e, "usage")
		u.Set("output_tokens", get(eu, "output_tokens"))
		if c := get(e, "context_management"); c != nil {
			s.snap.Set("context_management", c)
		}
		if c := get(e, "input_transformations"); c != nil {
			s.snap.Set("input_transformations", c)
		}
		for _, k := range []string{"input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens", "server_tool_use",
			"output_tokens_details", "iterations", "fallback_credit"} {
			if v := get(eu, k); v != nil {
				u.Set(k, v)
			}
		}
	}
	return extra, nil
}

// final is msg.to_dict(): blocks in the SDK's field order, and the tool-input errors the SDK raised while streaming.
func (s *accumulator) final() (Obj, error) {
	content := get(s.snap, "content").([]any)
	out := make([]any, len(content))
	for i, b := range content {
		out[i] = orderBlock(b.(Obj))
	}
	res := copyObj(s.snap)
	res.Set("content", out)
	return res, nil
}
