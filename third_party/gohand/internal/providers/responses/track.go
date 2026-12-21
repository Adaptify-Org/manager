package responses

import (
	"net"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/providers/common"
)

// SocketTracker tracks the live sockets of one in-flight call so a cancel cuts it even before response headers.
type SocketTracker struct {
	agent   Agent
	mu      sync.Mutex
	socks   []net.Conn
	aborted bool
}

func abortSocket(c net.Conn) {
	if c != nil {
		c.Close()
	}
}

// Track registers a socket; when the call is already aborted or cancelled the socket is cut and an error returned.
func (t *SocketTracker) Track(c net.Conn) error {
	if c == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.aborted || t.agent.Cancelled() {
		abortSocket(c)
		return errCancelled
	}
	t.socks = append(t.socks, c)
	return nil
}

type cancelErr struct{}

func (cancelErr) Error() string { return "cancelled" }

var errCancelled error = cancelErr{}

func (t *SocketTracker) Abort() {
	t.mu.Lock()
	t.aborted = true
	live := append([]net.Conn(nil), t.socks...)
	t.mu.Unlock()
	for _, c := range live {
		abortSocket(c)
	}
}

// trackedConn is _TrackedNetStream: a connection registered with the call's tracker when it is made. Python needs a
// wrapper class for each layer httpcore stacks on the socket (the raw stream, then start_tls's upgraded one, with
// __getattr__ forwarding everything else); in Go the embedded net.Conn forwards the rest, and the TLS session
// net/http starts runs over this very connection, so cutting it cuts the TLS stream too: start_tls needs no
// counterpart. It also applies the socket timeout to every read and write (Python's per-call settimeout).
type trackedConn struct {
	net.Conn
	d time.Duration
}

// newTrackedConn is _TrackedNetStream.__init__: track(sock). A call already aborted or cancelled gets its socket
// cut and the "cancelled" error, as SocketTracker.track raises OSError("cancelled").
func newTrackedConn(inner net.Conn, d time.Duration, track func(net.Conn) error) (net.Conn, error) {
	c := &trackedConn{Conn: inner, d: d}
	if err := track(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *trackedConn) Read(b []byte) (int, error) {
	c.Conn.SetReadDeadline(time.Now().Add(c.d))
	return c.Conn.Read(b)
}

func (c *trackedConn) Write(b []byte) (int, error) {
	c.Conn.SetWriteDeadline(time.Now().Add(c.d))
	return c.Conn.Write(b)
}

func newTracker(a Agent) *SocketTracker {
	t := &SocketTracker{agent: a}
	a.SetAbort(t.Abort)
	return t
}

func (t *SocketTracker) release() { t.agent.SetAbort(nil) }

var keepaliveData = regexp.MustCompile(`^data:[ \t\n\r\f\v]*\{[ \t\n\r\f\v]*"type"[ \t\n\r\f\v]*:[ \t\n\r\f\v]*"(?:ping|keepalive)"`)

// StallWatch is the idle limit of a stream, counted in reply data rather than in bytes.
// (_StallWatch.__enter__/__exit__ are Start and Finish; the Python context manager has no other Go form.)
type StallWatch struct {
	tracker *SocketTracker
	limit   float64
	seen    atomic.Int64
	mu      sync.Mutex
	done    chan struct{}
	once    sync.Once
	fired   atomic.Bool
}

func newStallWatch(t *SocketTracker, limit float64) *StallWatch {
	return &StallWatch{tracker: t, limit: limit, done: make(chan struct{})}
}

func (w *StallWatch) Fired() bool { return w.fired.Load() }
func (w *StallWatch) Data()       { w.seen.Store(time.Now().UnixNano()) }

func (w *StallWatch) Error() error {
	return &common.StreamStalled{Msg: "only keep-alives and no reply data for " + fmtG(w.limit) + " s"}
}

// Lines wraps an SSE line source: the data: lines of everything but a ping/keepalive event count as data.
func (w *StallWatch) Lines(next common.LineIter) common.LineIter {
	return func() ([]byte, error) {
		raw, err := next()
		if err != nil {
			if err.Error() == "EOF" {
				if serr := w.ended(); serr != nil {
					return nil, serr
				}
			}
			return nil, err
		}
		if len(raw) >= 5 && string(raw[:5]) == "data:" && !keepaliveData.Match(raw) {
			w.Data()
		}
		return raw, nil
	}
}

// ended is _StallWatch.ended: the stream ended without an error, but a socket cut by the watch can read as a clean
// end of the body, so a fired watch turns it into the stall.
func (w *StallWatch) ended() error {
	if w.Fired() {
		return w.Error()
	}
	return nil
}

func (w *StallWatch) run() {
	for {
		left := time.Duration(w.seen.Load()) + secs(w.limit) - time.Duration(time.Now().UnixNano())
		if left > 0 {
			select {
			case <-w.done:
				return
			case <-time.After(left):
			}
			continue
		}
		w.mu.Lock()
		select {
		case <-w.done:
			w.mu.Unlock()
			return
		default:
		}
		w.fired.Store(true)
		w.mu.Unlock()
		w.tracker.Abort()
		return
	}
}

func (w *StallWatch) Start() *StallWatch {
	w.Data()
	go w.run()
	return w
}

func (w *StallWatch) Stop() {
	w.mu.Lock()
	w.once.Do(func() { close(w.done) })
	w.mu.Unlock()
}

// Finish is __exit__: after a cut, any error but one the service reported becomes the stall.
func (w *StallWatch) Finish(err error) error {
	w.Stop()
	if w.Fired() && err != nil {
		switch err.(type) {
		case *common.StreamFailure, *common.HTTPStatusError:
			return err
		}
		return w.Error()
	}
	return err
}

func secs(s float64) time.Duration {
	if s > 1e9 {
		s = 1e9
	}
	return time.Duration(s * float64(time.Second))
}

func sortItems[T any](s []T, less func(i, j int) bool) {
	// stable insertion sort on a small slice (Python's sorted is stable)
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
