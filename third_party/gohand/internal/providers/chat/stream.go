package chat

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// ReadStream is Chat.read_stream: assemble a streamed Chat Completions call into a normalized response.
func (c Chat) ReadStream(r io.Reader, agent Agent) (*Object, error) {
	return c.readStream(r, agent, nil)
}

func (c Chat) readStream(r io.Reader, agent Agent, onRaw func([]byte)) (*Object, error) {
	var content, reasoning string
	var model, finish any
	reasoningDetails := []any{}
	calls := map[int64]*Object{}
	var usage any
	done, startedReasoning, refused := false, false, false
	var failure error
	_, managed := agent.Cfg().Get("manager")
	stream := func(kind string, data *Object) bool {
		if err := agent.OnStream(kind, data); err != nil {
			failure = err
			return false
		}
		return true
	}
	err := iterLines(r, onRaw, func(ev SSEEvent) bool {
		if strings.TrimSpace(ev.Data) == "[DONE]" {
			done = true
			return false
		}
		v, err := jsonx.Unmarshal(ev.Data)
		if err != nil {
			if managed {
				failure = &StreamInterrupted{"invalid stream event"}
				return false
			}
			return true // json.JSONDecodeError: skipped
		}
		chunk, ok := v.(*Object)
		if !ok {
			failure = fmt.Errorf("AttributeError: '%s' object has no attribute 'get'", pyTypeName(v))
			return false
		}
		if truthy(getAny(chunk, "error")) {
			e, ok := getAny(chunk, "error").(*Object)
			if !ok {
				e = obj("message", pyStr(getAny(chunk, "error")))
			}
			failure = NewStreamFailure(orElse(getAny(e, "code"), getAny(e, "type")),
				jsonx.MustMarshal(obj("error", e), jsonx.Default), nil)
			return false
		}
		model = orElse(getAny(chunk, "model"), model)
		if truthy(getAny(chunk, "usage")) {
			usage = getAny(chunk, "usage")
		}
		if managed && len(asList(getAny(chunk, "choices"))) > 1 {
			failure = &StreamInterrupted{"multiple streamed choices"}
			return false
		}
		for _, chAny := range asList(getAny(chunk, "choices")) {
			choice, ok := chAny.(*Object)
			if !ok {
				failure = fmt.Errorf("AttributeError: choice is %s", pyTypeName(chAny))
				return false
			}
			delta, _ := orElse(getAny(choice, "delta"), jsonx.NewObject()).(*Object)
			refused = refused || truthy(getAny(delta, "refusal"))
			if truthy(getAny(delta, "reasoning_details")) {
				reasoningDetails = MergeStreamList(reasoningDetails, getAny(delta, "reasoning_details"))
			}
			if truthy(getAny(delta, "reasoning_content")) || truthy(getAny(delta, "reasoning")) {
				if piece, ok := orElse(getAny(delta, "reasoning_content"), getAny(delta, "reasoning")).(string); ok {
					if !startedReasoning {
						startedReasoning = true
						if !stream("response.reasoning_summary_part.added", jsonx.NewObject()) {
							return false
						}
					}
					reasoning += piece
					if !stream("response.reasoning_summary_text.delta", obj("delta", piece)) {
						return false
					}
				}
			}
			if truthy(getAny(delta, "content")) {
				s, ok := getAny(delta, "content").(string)
				if !ok {
					failure = fmt.Errorf("TypeError: can only concatenate str (not \"%s\") to str", pyTypeName(getAny(delta, "content")))
					return false
				}
				content += s
				if !stream("response.output_text.delta", obj("delta", s)) {
					return false
				}
			}
			for _, tcAny := range asList(getAny(delta, "tool_calls")) {
				tc, ok := tcAny.(*Object)
				if !ok {
					failure = fmt.Errorf("AttributeError: tool call is %s", pyTypeName(tcAny))
					return false
				}
				idx := int64(len(calls))
				if iv, has := tc.Get("index"); has {
					n, ok := toInt(iv)
					if !ok {
						failure = fmt.Errorf("TypeError: int() argument must be a string or a number, not '%s'", pyTypeName(iv))
						return false
					}
					idx = n
				}
				if managed {
					if typ := getAny(tc, "type"); typ != nil && typ != "" && typ != "function" {
						failure = &StreamInterrupted{"invalid tool type"}
						return false
					}
					if existing := calls[idx]; existing != nil && truthy(getAny(tc, "id")) && getAny(existing, "id") != getAny(tc, "id") {
						failure = &StreamInterrupted{"conflicting call IDs"}
						return false
					}
				}
				slot, ok := calls[idx]
				if !ok {
					slot = obj("id", nil, "type", "function", "function", obj("name", "", "arguments", ""))
					calls[idx] = slot
				}
				slot.Set("id", orElse(getAny(tc, "id"), getAny(slot, "id")))
				fn, _ := orElse(getAny(tc, "function"), jsonx.NewObject()).(*Object)
				sf := getAny(slot, "function").(*Object)
				sf.Set("name", getAny(sf, "name").(string)+strOr(getAny(fn, "name")))
				sf.Set("arguments", getAny(sf, "arguments").(string)+strOr(getAny(fn, "arguments")))
				// Keep vendor tool-call fields (e.g. Gemini 2.5/3 `extra_content.google.thought_signature`).
				tc.Each(func(k string, v any) bool {
					if k == "index" || k == "id" || k == "type" || k == "function" || v == nil {
						return true
					}
					if vo, ok := v.(*Object); ok {
						if so, ok := getAny(slot, k).(*Object); ok {
							m := copyObj(so)
							vo.Each(func(k2 string, v2 any) bool { m.Set(k2, v2); return true })
							slot.Set(k, m)
							return true
						}
					}
					slot.Set(k, v)
					return true
				})
			}
			finish = orElse(getAny(choice, "finish_reason"), finish)
		}
		return true
	})
	if failure != nil {
		return nil, failure
	}
	if err != nil {
		return nil, err
	}
	if _, managed := agent.Cfg().Get("manager"); managed && len(calls) > 0 && (!done || finish != "tool_calls") {
		return nil, &StreamInterrupted{"incomplete tool response"}
	}
	if !done && finish == nil {
		return nil, &StreamInterrupted{"the stream ended before its final chunk"}
	}
	if startedReasoning {
		if !stream("response.reasoning_summary_part.done", jsonx.NewObject()) {
			return nil, failure
		}
	}
	if !stream("response.output_item.done", jsonx.NewObject()) || !stream("response.completed", jsonx.NewObject()) {
		return nil, failure
	}
	var cval any = content
	if content == "" {
		if len(calls) > 0 {
			cval = ""
		} else {
			cval = nil
		}
	}
	msg := obj("role", "assistant", "content", cval)
	if len(calls) > 0 {
		idxs := make([]int64, 0, len(calls))
		for i := range calls {
			idxs = append(idxs, i)
		}
		sort.Slice(idxs, func(a, b int) bool { return idxs[a] < idxs[b] })
		tcs := make([]any, len(idxs))
		for n, i := range idxs {
			c := calls[i]
			if managed && (i != int64(n) || !truthy(getAny(c, "id"))) {
				return nil, &StreamInterrupted{"invalid streamed tool call"}
			}
			c.Set("id", orElse(getAny(c, "id"), fmt.Sprintf("call_%d", n)))
			tcs[n] = c
		}
		msg.Set("tool_calls", tcs)
	}
	if reasoning != "" {
		msg.Set("reasoning_content", reasoning)
	}
	if len(reasoningDetails) > 0 {
		msg.Set("reasoning_details", reasoningDetails)
	}
	u, _ := usage.(*Object)
	resp := finalResponse(msg, c.Usage(u), model, finish, refused || finish == "content_filter")
	if _, managed := agent.Cfg().Get("manager"); managed {
		captureUsage(resp, u)
	}
	return resp, nil
}
