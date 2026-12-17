package chat

import "github.com/SARTHAK2511/GoHand/internal/jsonx"

// OtherURLImage is providers._OTHER_URL_IMAGE.
const OtherURLImage = "[harness] an image that was not inline data was left out when the transcript changed format"

func urlOf(raw any) any {
	if o, ok := raw.(*Object); ok {
		return getAny(o, "url")
	}
	return raw
}

// ResponsesParts is providers._responses_parts: Messages/Chat content blocks as Responses input parts.
func ResponsesParts(blocks []any) []any {
	out := []any{}
	for _, bAny := range blocks {
		b, ok := bAny.(*Object)
		if !ok {
			continue
		}
		switch t := getAny(b, "type"); {
		case (t == "text" || t == "input_text" || t == "output_text") && truthy(getAny(b, "text")):
			out = append(out, obj("type", "input_text", "text", getAny(b, "text")))
		case t == "image":
			src, _ := orElse(getAny(b, "source"), jsonx.NewObject()).(*Object)
			if src != nil && getAny(src, "type") == "base64" {
				out = append(out, obj("type", "input_image",
					"image_url", "data:"+pyStr(getAny(src, "media_type"))+";base64,"+pyStr(getAny(src, "data"))))
			} else {
				out = append(out, obj("type", "input_text", "text", OtherURLImage))
			}
		case t == "image_url":
			if url := urlOf(getAny(b, "image_url")); truthy(url) {
				out = append(out, obj("type", "input_image", "image_url", pyStr(url)))
			}
		case t == "input_image" && truthy(getAny(b, "image_url")):
			out = append(out, obj("type", "input_image", "image_url", pyStr(getAny(b, "image_url"))))
		}
	}
	return out
}

// ResponsesToChat is providers.responses_to_chat: a Responses transcript as Chat Completions messages.
// Encrypted reasoning is dropped.
func ResponsesToChat(items []any) []any {
	out := []*Object{}
	chat := Chat{}
	last := func() *Object {
		if len(out) == 0 {
			return nil
		}
		return out[len(out)-1]
	}
	for _, itAny := range items {
		it := itAny.(*Object)
		t, role := getAny(it, "type"), getAny(it, "role")
		switch {
		case t == "reasoning":
			continue
		case t == "function_call":
			call := obj("id", getAny(it, "call_id"), "type", "function", "function", obj(
				"name", orElse(getAny(it, "name"), ""), "arguments", orElse(getAny(it, "arguments"), "{}")))
			if l := last(); l != nil && getAny(l, "role") == "assistant" {
				tcs, _ := getAny(l, "tool_calls").([]any)
				l.Set("tool_calls", append(tcs, call))
			} else {
				out = append(out, obj("role", "assistant", "content", "", "tool_calls", []any{call}))
			}
		case t == "function_call_output":
			o := getAny(it, "output")
			var content any = o
			if !isStr(o) {
				content = Plain(o)
			}
			out = append(out, obj("role", "tool", "tool_call_id", getAny(it, "call_id"), "content", content))
		case role == "developer" || role == "system":
			out = append(out, chat.Note(Plain(getAny(it, "content"))))
		case role == "user":
			c := getAny(it, "content")
			if isStr(c) {
				out = append(out, obj("role", "user", "content", c))
			} else {
				out = append(out, chat.User(ResponsesParts(asList(c))))
			}
		case role == "assistant":
			text := Plain(getAny(it, "content"))
			if text != "" {
				if l := last(); l != nil && getAny(l, "role") == "assistant" && !truthy(getAny(l, "tool_calls")) {
					l.Set("content", strOr(getAny(l, "content"))+text)
				} else {
					out = append(out, obj("role", "assistant", "content", text))
				}
			}
		}
	}
	res := make([]any, len(out))
	for i, o := range out {
		res[i] = o
	}
	return res
}

// ChatToResponses is providers.chat_to_responses: a Chat Completions transcript as Responses items.
// Vendor-specific reasoning fields are left out.
func ChatToResponses(items []any) []any {
	out := []any{}
	for _, itAny := range items {
		it := itAny.(*Object)
		role, c := getAny(it, "role"), getAny(it, "content")
		switch role {
		case "system", "developer":
			out = append(out, obj("type", "message", "role", "developer",
				"content", []any{obj("type", "input_text", "text", Plain(c))}))
		case "user":
			var parts []any
			if isStr(c) {
				parts = []any{obj("type", "input_text", "text", c)}
			} else {
				parts = ResponsesParts(asList(c))
			}
			if len(parts) > 0 {
				out = append(out, obj("type", "message", "role", "user", "content", parts))
			}
		case "assistant":
			if text := Plain(c); text != "" {
				out = append(out, obj("type", "message", "role", "assistant",
					"content", []any{obj("type", "output_text", "text", text)}))
			}
			for _, tc := range asList(getAny(it, "tool_calls")) {
				fn, _ := orElse(getAny(tc, "function"), jsonx.NewObject()).(*Object)
				out = append(out, obj("type", "function_call", "call_id", getAny(tc, "id"), "name", getAny(fn, "name"),
					"arguments", orElse(getAny(fn, "arguments"), "{}")))
			}
		case "tool":
			var o any = c
			if !isStr(c) {
				o = Plain(c)
			}
			out = append(out, obj("type", "function_call_output", "call_id", getAny(it, "tool_call_id"), "output", o))
		}
	}
	return out
}
