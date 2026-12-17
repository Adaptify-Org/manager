package common

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

const (
	COPILOT   = "copilot"
	RESPONSES = "openai-responses"
	ANTHROPIC = "anthropic"
	CHAT      = "openai-chat"
)

// StreamFailure: the stream reported a failure (`response.failed` or an `error` event) after the HTTP 200.
// Code is the service's code (nil for Python None).
type StreamFailure struct {
	Code       any
	Body       string
	RetryAfter *float64
	msg        string
}

// NewStreamFailure mirrors StreamFailure.__init__, including the retry_after_ms probe of the body.
func NewStreamFailure(code any, body string, retryAfter *float64) *StreamFailure {
	c := "error"
	if Truthy(code) {
		c = PyStr(code)
	}
	f := &StreamFailure{Code: code, Body: body, RetryAfter: retryAfter, msg: c + ": " + Runes(body, 2000)}
	if retryAfter == nil {
		if data, err := jsonx.Unmarshal(body); err == nil {
			if d, ok := data.(*jsonx.Object); ok {
				e := d
				if x := Get(d, "error"); Truthy(x) {
					if eo, ok := x.(*jsonx.Object); ok {
						e = eo
					} else {
						return f // a str/list has no usable retry_after_ms (TypeError/AttributeError in Python)
					}
				}
				if ms, ok := e.Get("retry_after_ms"); ok {
					if v, ok := PyFloat(ms); ok {
						f.RetryAfter = retryAfterSeconds(v/1000, true)
					}
				}
			}
		}
	}
	return f
}

func (e *StreamFailure) Error() string { return e.msg }

// StreamInterrupted: the stream ended before its final event; the request did not succeed.
type StreamInterrupted struct{ Msg string }

func (e *StreamInterrupted) Error() string { return e.Msg }

// StreamStalled: the connection stayed alive on keep-alives, but no part of the reply came within the idle limit.
// It is a timeout (Python: a TimeoutError subclass).
type StreamStalled struct{ Msg string }

func (e *StreamStalled) Error() string   { return e.Msg }
func (e *StreamStalled) Timeout() bool   { return true }
func (e *StreamStalled) Temporary() bool { return true }

// HTTPStatusError: an API answered with an error status.
type HTTPStatusError struct {
	Status     int
	Body       string
	RetryAfter *float64
}

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.Status) }

// LineIter yields one raw line (including its "\n") per call and io.EOF at the end of the stream.
type LineIter func() ([]byte, error)

// IterSSE calls yield with the (event, data) pairs of a server-sent-events byte stream; yield returns false to
// stop. event is nil when the block had none (Python None).
func IterSSE(lines LineIter, yield func(event *string, data string) (bool, error)) error {
	var event *string
	var data []string
	for {
		raw, err := lines()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		line := strings.TrimRight(DecodeReplace(raw), "\r\n")
		if line == "" {
			if len(data) > 0 {
				if cont, err := yield(event, strings.Join(data, "\n")); err != nil || !cont {
					return err
				}
			}
			event, data = nil, nil
			continue
		}
		if line[0] == ':' {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			v := value
			event = &v
		case "data":
			data = append(data, value)
		}
	}
	if len(data) > 0 {
		_, err := yield(event, strings.Join(data, "\n"))
		return err
	}
	return nil
}

// ReadStream assembles a streamed Responses API call into the response object a non-streamed call returns.
func ReadStream(lines LineIter, listener func(kind string, d *jsonx.Object)) (*jsonx.Object, error) {
	type item struct {
		idx int64
		it  any
	}
	var items []item
	var result *jsonx.Object
	err := IterSSE(lines, func(event *string, data string) (bool, error) {
		if strings.TrimSpace(data) == "[DONE]" {
			return false, nil
		}
		v, err := jsonx.Unmarshal(data)
		if err != nil {
			return true, nil
		}
		d, ok := v.(*jsonx.Object)
		if !ok {
			return false, fmt.Errorf("AttributeError: '%s' object has no attribute 'get'", TypeName(v))
		}
		kind := ""
		if t := Get(d, "type"); Truthy(t) {
			kind = Str(t)
			if _, isStr := t.(string); !isStr {
				kind = "\x00"
			}
		} else if event != nil {
			kind = *event
		}
		if listener != nil {
			listener(kind, d)
		}
		switch kind {
		case "response.output_item.done":
			if it, ok := Get(d, "item").(*jsonx.Object); ok {
				idx := int64(len(items))
				if raw, has := d.Get("output_index"); has {
					n, ok := PyInt(raw)
					if !ok {
						return false, fmt.Errorf("TypeError: int() argument must be a string or a number, not '%s'", TypeName(raw))
					}
					idx = n
				}
				items = append(items, item{idx, it})
			}
		case "response.completed", "response.incomplete":
			final := Copy(Obj(Get(d, "response")))
			if len(items) > 0 {
				sort.SliceStable(items, func(i, j int) bool { return items[i].idx < items[j].idx })
				out := make([]any, len(items))
				for i, it := range items {
					out[i] = it.it
				}
				final.Set("output", out)
			}
			result = final
			return false, nil
		case "response.failed":
			e := Obj(Get(Obj(Get(d, "response")), "error"))
			return false, NewStreamFailure(Get(e, "code"), jsonx.MustMarshal(jsonx.Obj("error", e), jsonx.Default), nil)
		case "error":
			code := Get(d, "code")
			if !Truthy(code) {
				code = Get(Obj(Get(d, "error")), "code")
			}
			return false, NewStreamFailure(code, data, nil)
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, &StreamInterrupted{"the stream ended before response.completed"}
	}
	return result, nil
}

// CheckJSONReply vets a non-streamed reply that came with HTTP 200 (see providers.check_json_reply).
func CheckJSONReply(data any, complete func(*jsonx.Object) bool) (*jsonx.Object, error) {
	d, ok := data.(*jsonx.Object)
	if !ok {
		return nil, &StreamInterrupted{"the API returned " + TypeName(data) + " instead of a response object"}
	}
	if e := Get(d, "error"); Truthy(e) {
		eo, isObj := e.(*jsonx.Object)
		if !isObj {
			eo = jsonx.Obj("message", PyStr(e))
		}
		code := Get(eo, "code")
		if !Truthy(code) {
			code = Get(eo, "type")
		}
		return nil, NewStreamFailure(code, jsonx.MustMarshal(jsonx.Obj("error", eo), jsonx.Default), nil)
	}
	if !complete(d) {
		return nil, &StreamInterrupted{"the API returned an unfinished response: " + Runes(jsonx.MustMarshal(d, jsonx.Default), 500)}
	}
	return d, nil
}

func retryAfterSeconds(seconds float64, ok bool) *float64 {
	if !ok || math.IsInf(seconds, 0) || math.IsNaN(seconds) {
		return nil
	}
	if seconds < 0 {
		seconds = 0
	}
	return &seconds
}

// RetryAfterRaw parses one Retry-After value: seconds, or an HTTP date.
func RetryAfterRaw(raw string) *float64 {
	if f, ok := pyFloatText(raw); ok {
		return retryAfterSeconds(f, true)
	}
	t, err := mail.ParseDate(strings.TrimSpace(raw))
	if err != nil {
		if t, err = http.ParseTime(strings.TrimSpace(raw)); err != nil {
			return nil
		}
	}
	return retryAfterSeconds(float64(t.UnixNano())/1e9-float64(time.Now().UnixNano())/1e9, true)
}

// RetryAfterHeader is _retry_after(response headers).
func RetryAfterHeader(h http.Header) *float64 {
	if h == nil {
		return nil
	}
	if v := h.Values("Retry-After"); len(v) > 0 {
		return RetryAfterRaw(v[0])
	}
	return nil
}

// RetryAfterMap is _retry_after for a dict with lower-case keys (the WebSocket handshake headers).
func RetryAfterMap(h map[string]string) *float64 {
	if v, ok := h["Retry-After"]; ok {
		return RetryAfterRaw(v)
	}
	if v, ok := h["retry-after"]; ok {
		return RetryAfterRaw(v)
	}
	return nil
}

// KeepAliveGrace: a connection with keep-alives gets several times the silent one's limit.
const KeepAliveGrace = 4

// ResponseTimeout is response_timeout(agent), in seconds; cfg is the agent's config. err is Python's ValueError
// for a stream_idle_timeout_ms that float() rejects.
func ResponseTimeout(cfg *jsonx.Object) (float64, error) {
	var value any = int64(300000)
	if v := Get(cfg, "stream_idle_timeout_ms"); v != nil {
		value = v
	}
	f, ok := PyFloat(value)
	if !ok {
		return 0, fmt.Errorf("ValueError: could not convert stream_idle_timeout_ms %s to float", PyStr(value))
	}
	f /= 1000
	if f > 0.001 {
		return f, nil
	}
	return 0.001, nil
}

// StallTimeout is stall_timeout(agent): seconds a stream may carry keep-alives without any part of the reply.
func StallTimeout(cfg *jsonx.Object) (float64, error) {
	t, err := ResponseTimeout(cfg)
	return t * KeepAliveGrace, err
}

// ImageMime sniffs a supported image MIME type from the leading bytes ("" when it is not one).
func ImageMime(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	}
	return ""
}

// DataURL is _data_url: (media type, base64 data) from a data: URL.
func DataURL(url string) (media, data string, ok bool) {
	if !strings.HasPrefix(url, "data:") || !strings.Contains(url, ";base64,") {
		return "", "", false
	}
	media, data, _ = strings.Cut(url[5:], ";base64,")
	return media, data, true
}

// Text is _text(parts): the text/output_text parts joined (a plain string is returned as it is).
func Text(parts any) string {
	if s, ok := parts.(string); ok {
		return s
	}
	l, _ := parts.([]any)
	var sb strings.Builder
	for _, p := range l {
		if o, ok := p.(*jsonx.Object); ok {
			if t := Str(Get(o, "type")); t == "text" || t == "output_text" {
				if v, has := o.Get("text"); has {
					sb.WriteString(PyStr(v))
				}
			}
		}
	}
	return sb.String()
}

// ImageRemoved replaces an image the API rejected.
const ImageRemoved = "[harness] an attached image was removed because the API rejected it as invalid image data]"

// Deployment is the name a request carries for model (see providers.deployment); accounts is the config value.
func Deployment(model, accounts any) string {
	name := ""
	if Truthy(model) {
		name = PyStr(model)
	}
	if acc, ok := accounts.(*jsonx.Object); ok {
		var out string
		found := false
		acc.Each(func(prefix string, account any) bool {
			if prefix != "" && Truthy(account) && strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
				out = strings.TrimRight(prefix, "-") + "/" + name[len(prefix):] + "@" + PyStr(account)
				found = true
				return false
			}
			return true
		})
		if found {
			return out
		}
	}
	return name
}
