// Adapted from GoHand internal/providers/chat/sse.go, 133fd0c (MIT).
// Copyright (c) Microsoft Corporation and 2026 GoHand contributors.
// See packaging/THIRD_PARTY_NOTICES.
package provider

import (
	"bufio"
	"io"
	"strings"
)

// sseEvent is one (event, data) pair; HasEvent false is Python's None.
type sseEvent struct {
	Event    string
	HasEvent bool
	Data     string
}

// iterSSE delivers whole events (including multiline data and comments).
func iterSSE(r io.Reader, fn func(sseEvent) bool) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var event string
	hasEvent := false
	var data []string
	handle := func(raw []byte) bool {
		line := strings.TrimRight(strings.ToValidUTF8(string(raw), "�"), "\r\n")
		if line == "" {
			if len(data) > 0 {
				if !fn(sseEvent{event, hasEvent, strings.Join(data, "\n")}) {
					return false
				}
			}
			event, hasEvent, data = "", false, nil
			return true
		}
		if strings.HasPrefix(line, ":") {
			return true
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event, hasEvent = value, true
		case "data":
			data = append(data, value)
		}
		return true
	}
	for {
		raw, err := br.ReadBytes('\n')
		if len(raw) > 0 {
			if !handle(raw) {
				return nil
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}
	}
	if len(data) > 0 {
		fn(sseEvent{event, hasEvent, strings.Join(data, "\n")})
	}
	return nil
}
