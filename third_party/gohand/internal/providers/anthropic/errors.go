package anthropic

import "fmt"

// HTTPStatusError is an API answer with an error status (or an `error` event in the stream).
type HTTPStatusError struct {
	Status     int
	Body       string
	RetryAfter *float64
}

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.Status) }

// StreamInterrupted: the stream ended before its final event; the request did not succeed.
type StreamInterrupted struct{ Msg string }

func (e *StreamInterrupted) Error() string { return e.Msg }

// StreamStalled: the connection stayed alive on keep-alives, but no part of the reply came within the idle limit.
type StreamStalled struct{ Msg string }

func (e *StreamStalled) Error() string { return e.Msg }

// TimeoutError is Python's TimeoutError (a timed-out call).
type TimeoutError struct{ Msg string }

func (e *TimeoutError) Error() string { return e.Msg }

// ConnectionError is Python's ConnectionError.
type ConnectionError struct{ Msg string }

func (e *ConnectionError) Error() string { return e.Msg }

// ValueError is Python's ValueError (a bad configuration).
type ValueError struct{ Msg string }

func (e *ValueError) Error() string { return e.Msg }
