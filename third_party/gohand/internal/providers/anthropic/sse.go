package anthropic

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// sseEvent is one dispatched server-sent event as the SDK's SSEDecoder yields it.
type sseEvent struct {
	event string // "" is None
	data  string
}

// sseDecoder mirrors anthropic._streaming.SSEDecoder: lines end in \n, \r or \r\n, and an event is dispatched on a
// blank line when anything was set; a final event without a blank line after it is dropped.
type sseDecoder struct {
	r       *bufio.Reader
	event   string
	data    []string
	lastID  string
	hasID   bool
	retry   bool
	scratch []byte
}

func newSSE(r io.Reader) *sseDecoder { return &sseDecoder{r: bufio.NewReaderSize(r, 64<<10)} }

func (d *sseDecoder) line() (string, error) {
	d.scratch = d.scratch[:0]
	for {
		c, err := d.r.ReadByte()
		if err != nil {
			if err == io.EOF && len(d.scratch) > 0 {
				return string(d.scratch), nil
			}
			return "", err
		}
		switch c {
		case '\n':
			return string(d.scratch), nil
		case '\r':
			if p, err := d.r.Peek(1); err == nil && p[0] == '\n' {
				d.r.ReadByte()
			}
			return string(d.scratch), nil
		}
		d.scratch = append(d.scratch, c)
	}
}

// next returns the next dispatched event; io.EOF at the end of the stream.
func (d *sseDecoder) next() (sseEvent, error) {
	for {
		line, err := d.line()
		if err != nil {
			return sseEvent{}, err
		}
		if !utf8.ValidString(line) {
			return sseEvent{}, &decodeError{"'utf-8' codec can't decode bytes in an SSE line"}
		}
		if line == "" {
			if d.event == "" && len(d.data) == 0 && !d.hasID && !d.retry {
				continue
			}
			ev := sseEvent{event: d.event, data: strings.Join(d.data, "\n")}
			d.event, d.data, d.retry = "", nil, false
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch name {
		case "event":
			d.event = value
		case "data":
			d.data = append(d.data, value)
		case "id":
			if !strings.Contains(value, "\x00") {
				d.lastID, d.hasID = value, true
			}
		case "retry":
			if _, err := strconv.Atoi(value); err == nil {
				d.retry = true
			}
		}
	}
}

type decodeError struct{ msg string }

func (e *decodeError) Error() string { return e.msg }
