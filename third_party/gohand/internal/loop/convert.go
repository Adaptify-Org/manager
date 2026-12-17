package loop

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/chat"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
)

// AnthropicToResponses is providers.to_responses(): a Messages API transcript as Responses items. Thinking blocks
// only verify for the model that wrote them, so they are left out; an image inside a tool result follows the
// output as a user message.
func AnthropicToResponses(items []any) []any {
	out := []any{}
	for _, x := range items {
		it, _ := x.(*jsonx.Object)
		role, c := get(it, "role"), get(it, "content")
		if role == "system" {
			out = append(out, obj("type", "message", "role", "developer",
				"content", []any{obj("type", "input_text", "text", chat.Plain(c))}))
			continue
		}
		var blocks []any
		if s, ok := c.(string); ok {
			blocks = []any{obj("type", "text", "text", s)}
		} else if truthy(c) {
			l, _ := c.([]any)
			for _, b := range l {
				if bo, ok := b.(*jsonx.Object); ok {
					blocks = append(blocks, bo)
				}
			}
		}
		switch role {
		case "assistant":
			var texts []any
			for _, b := range blocks {
				bo := b.(*jsonx.Object)
				switch {
				case get(bo, "type") == "text" && truthy(get(bo, "text")):
					texts = append(texts, obj("type", "output_text", "text", get(bo, "text")))
				case get(bo, "type") == "tool_use":
					if len(texts) > 0 {
						out = append(out, obj("type", "message", "role", "assistant", "content", texts))
						texts = nil
					}
					var in any = jsonx.NewObject()
					if v := get(bo, "input"); truthy(v) {
						in = v
					}
					out = append(out, obj("type", "function_call", "call_id", get(bo, "id"), "name", get(bo, "name"),
						"arguments", dumpsASCII(in)))
				}
			}
			if len(texts) > 0 {
				out = append(out, obj("type", "message", "role", "assistant", "content", texts))
			}
		case "user":
			var parts []any
			for _, b := range blocks {
				bo := b.(*jsonx.Object)
				if get(bo, "type") == "tool_result" {
					rc := get(bo, "content")
					var sub []any
					var text string
					if l, ok := rc.([]any); ok {
						sub = chat.ResponsesParts(l)
						text = chat.Plain(rc)
					} else if truthy(rc) {
						text = pyx.Str(rc)
					}
					out = append(out, obj("type", "function_call_output", "call_id", get(bo, "tool_use_id"), "output", text))
					var images []any
					for _, p := range sub {
						if get(p.(*jsonx.Object), "type") == "input_image" {
							images = append(images, p)
						}
					}
					if len(images) > 0 {
						out = append(out, obj("type", "message", "role", "user", "content", images))
					}
				} else {
					parts = append(parts, chat.ResponsesParts([]any{b})...)
				}
			}
			if len(parts) > 0 {
				out = append(out, obj("type", "message", "role", "user", "content", parts))
			}
		}
	}
	return out
}

var anthropicToolID = regexp.MustCompile(`\A[a-zA-Z0-9_-]{1,64}\n?\z`)

// anthropicID is providers._anthropic_id: Anthropic rejects tool_use IDs outside ^[a-zA-Z0-9_-]{1,64}$ (Responses
// IDs may have | or more than 64 characters). Python's $ also matches before a trailing newline.
func anthropicID(raw any, mapping map[string]string) string {
	s := ""
	if truthy(raw) {
		s = str(raw)
	}
	if m, ok := mapping[s]; ok {
		return m
	}
	if anthropicToolID.MatchString(s) {
		used := false
		for _, v := range mapping {
			if v == s {
				used = true
				break
			}
		}
		if !used {
			mapping[s] = s
			return s
		}
	}
	var sb strings.Builder
	for _, r := range s {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	stem := sb.String()
	if len(stem) > 48 {
		stem = stem[:48]
	}
	stem = strings.Trim(stem, "_")
	if stem == "" {
		stem = "call"
	}
	sum := sha256.Sum256([]byte(s))
	cand := stem + "_" + hex.EncodeToString(sum[:])[:12]
	if len(cand) > 64 {
		cand = cand[:64]
	}
	mapping[s] = cand
	return cand
}

// anthropicParts is providers._anthropic_parts: Responses/Chat content as Messages API content blocks.
func anthropicParts(content any) []any {
	out := []any{}
	if s, ok := content.(string); ok {
		if s != "" {
			out = append(out, obj("type", "text", "text", s))
		}
		return out
	}
	l, _ := content.([]any)
	for _, x := range l {
		p, ok := x.(*jsonx.Object)
		if !ok {
			continue
		}
		switch t := get(p, "type"); {
		case (t == "input_text" || t == "output_text" || t == "text") && truthy(get(p, "text")):
			out = append(out, obj("type", "text", "text", get(p, "text")))
		case t == "refusal" && truthy(get(p, "refusal")):
			out = append(out, obj("type", "text", "text", get(p, "refusal")))
		case t == "input_image" || t == "image_url":
			var url any = get(p, "image_url")
			if o, ok := url.(*jsonx.Object); ok {
				url = get(o, "url")
			}
			u := ""
			if truthy(url) {
				u = str(url)
			}
			if media, data, ok := common.DataURL(u); ok {
				out = append(out, obj("type", "image", "source", obj("type", "base64", "media_type", media, "data", data)))
			} else {
				out = append(out, obj("type", "text", "text", chat.OtherURLImage))
			}
		}
	}
	return out
}

// ToAnthropic is providers.to_anthropic: a Responses transcript as Messages API messages. Encrypted reasoning only
// works for the model that wrote it, so it is left out; calls and their outputs become tool_use / tool_result
// blocks with valid IDs.
func ToAnthropic(items []any) []any {
	out := []any{}
	idMap := map[string]string{}
	push := func(role string, blocks []any) {
		if len(blocks) == 0 {
			return
		}
		if role == "assistant" && len(out) > 0 {
			if last := out[len(out)-1].(*jsonx.Object); get(last, "role") == "assistant" {
				c, _ := get(last, "content").([]any)
				last.Set("content", append(c, blocks...))
				return
			}
		}
		out = append(out, obj("role", role, "content", append([]any{}, blocks...)))
	}
	for _, x := range items {
		it, ok := x.(*jsonx.Object)
		if !ok {
			continue
		}
		t, role := get(it, "type"), get(it, "role")
		switch {
		case t == "function_call":
			var inp any = jsonx.NewObject()
			if a := get(it, "arguments"); truthy(a) {
				if s, ok := a.(string); ok {
					if v, err := jsonx.UnmarshalBytes([]byte(s)); err == nil {
						inp = v
					}
				}
			}
			if _, ok := inp.(*jsonx.Object); !ok {
				inp = jsonx.NewObject()
			}
			push("assistant", []any{obj("type", "tool_use", "id", anthropicID(get(it, "call_id"), idMap),
				"name", get(it, "name"), "input", inp)})
		case t == "function_call_output":
			o := get(it, "output")
			var content any
			if s, ok := o.(string); ok {
				content = s
			} else if parts := anthropicParts(o); len(parts) > 0 {
				content = parts
			} else {
				content = ""
			}
			push("user", []any{obj("type", "tool_result", "tool_use_id", anthropicID(get(it, "call_id"), idMap),
				"content", content)})
		case t == "reasoning":
		case role == "developer" || role == "system":
			out = append(out, obj("role", "system", "content", chat.Plain(get(it, "content"))))
		case role == "user" || role == "assistant":
			push(role.(string), anthropicParts(get(it, "content")))
		}
	}
	return out
}

// Convert is providers.convert: items in the transcript format of dst, or nil (false) when src or dst is unknown.
func Convert(items []any, src, dst string) ([]any, bool) {
	known := func(n string) bool { return n == RESPONSES || n == ANTHROPIC || n == CHAT || n == COPILOT }
	if src == dst && known(src) {
		return items, true
	}
	var toResp, fromResp func([]any) []any
	switch src {
	case RESPONSES:
		toResp = func(x []any) []any { return x }
	case ANTHROPIC:
		toResp = AnthropicToResponses
	case CHAT, COPILOT:
		toResp = chat.ChatToResponses
	}
	switch dst {
	case RESPONSES:
		fromResp = func(x []any) []any { return x }
	case ANTHROPIC:
		fromResp = ToAnthropic
	case CHAT, COPILOT:
		fromResp = chat.ResponsesToChat
	}
	if toResp == nil || fromResp == nil {
		return nil, false
	}
	return fromResp(toResp(items)), true
}
