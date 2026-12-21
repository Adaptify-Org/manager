package chat

import (
	"fmt"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// StreamFailure: the stream or a 200 body reported a failure (providers.StreamFailure).
type StreamFailure struct {
	Code       any // str or nil
	Body       string
	RetryAfter *float64
	msg        string
}

// NewStreamFailure mirrors StreamFailure.__init__, including the retry_after_ms lookup in the body.
func NewStreamFailure(code any, body string, retryAfter *float64) *StreamFailure {
	f := &StreamFailure{Code: code, Body: body, RetryAfter: retryAfter}
	c := "error"
	if truthy(code) {
		c = pyStr(code)
	}
	f.msg = c + ": " + runeSlice(body, 0, 2000)
	if retryAfter == nil {
		if data, err := jsonx.Unmarshal(body); err == nil {
			if d, ok := data.(*Object); ok {
				e := orElse(getAny(d, "error"), d)
				if eo, ok := e.(*Object); ok {
					if v, ok := eo.Get("retry_after_ms"); ok {
						if ms, ok := toFloat(v); ok {
							f.RetryAfter = retryAfterValue(ms / 1000)
						}
					}
				}
			}
		}
	}
	return f
}

func (e *StreamFailure) Error() string { return e.msg }

// StreamInterrupted: the stream ended before its final event.
type StreamInterrupted struct{ Msg string }

func (e *StreamInterrupted) Error() string { return e.Msg }

// StreamStalled: keep-alives only, no reply data within the idle limit (a TimeoutError in Python).
type StreamStalled struct{ Msg string }

func (e *StreamStalled) Error() string { return e.Msg }

// Timeout lets net.Error-style checks see it as a timeout, as Python's TimeoutError subclass is one.
func (e *StreamStalled) Timeout() bool   { return true }
func (e *StreamStalled) Temporary() bool { return false }

// HTTPStatusError: an API answered with an error status (providers.HTTPStatusError).
type HTTPStatusError struct {
	Status     int
	Body       string
	RetryAfter *float64
}

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.Status) }

// IMAGE_REMOVED is providers.IMAGE_REMOVED (including its unbalanced bracket).
const ImageRemoved = "[harness] an attached image was removed because the API rejected it as invalid image data]"

// CheckJSONReply is providers.check_json_reply for a non-streamed 200 body.
func CheckJSONReply(data any, complete func(*Object) bool) (*Object, error) {
	d, ok := data.(*Object)
	if !ok {
		return nil, &StreamInterrupted{"the API returned " + pyTypeName(data) + " instead of a response object"}
	}
	if truthy(getAny(d, "error")) {
		var err *Object
		if e, ok := getAny(d, "error").(*Object); ok {
			err = e
		} else {
			err = obj("message", pyStr(getAny(d, "error")))
		}
		return nil, NewStreamFailure(orElse(getAny(err, "code"), getAny(err, "type")),
			jsonx.MustMarshal(obj("error", err), jsonx.Default), nil)
	}
	if !complete(d) {
		return nil, &StreamInterrupted{"the API returned an unfinished response: " + runeSlice(jsonx.MustMarshal(d, jsonx.Default), 0, 500)}
	}
	return d, nil
}
