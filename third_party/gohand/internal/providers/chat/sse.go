package chat

import (
	"bufio"
	"bytes"
	"io"
	"strings"
)

// SSEEvent is one (event, data) pair; HasEvent false is Python's None.
type SSEEvent struct {
	Event    string
	HasEvent bool
	Data     string
}

// IterSSE is providers.iter_sse over a byte stream. Lines are split on "\n" only (as an HTTP response's iterator
// does), decoded with errors="replace", and stripped of trailing CR/LF. fn returning false stops the iteration.
// A read error (a cut connection) is returned after the lines read so far were delivered.
func IterSSE(r io.Reader, fn func(SSEEvent) bool) error {
	return iterLines(r, nil, fn)
}

// iterLines also reports every raw line to onRaw (the stall watch).
func iterLines(r io.Reader, onRaw func([]byte), fn func(SSEEvent) bool) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var event string
	hasEvent := false
	var data []string
	handle := func(raw []byte) bool {
		if onRaw != nil {
			onRaw(raw)
		}
		line := strings.TrimRight(decodeReplace(raw), "\r\n")
		if line == "" {
			if len(data) > 0 {
				if !fn(SSEEvent{event, hasEvent, strings.Join(data, "\n")}) {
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
			if !handle(bytes.Clone(raw)) {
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
		fn(SSEEvent{event, hasEvent, strings.Join(data, "\n")})
	}
	return nil
}
