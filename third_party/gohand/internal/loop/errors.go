package loop

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"syscall"
	"unicode"

	"github.com/SARTHAK2511/GoHand/internal/auth"
	"github.com/SARTHAK2511/GoHand/internal/compaction"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/anthropic"
	"github.com/SARTHAK2511/GoHand/internal/providers/chat"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
	"github.com/SARTHAK2511/GoHand/internal/textutil"
)

const (
	RetryDelayS           = 0.2
	ConnectionRetryDelayS = 5.0
	UsageLimitCode        = "subscription_sharing_usage_limit_exceeded"
	LocalRefusedTries     = 3
)

// NonRetryableCodes are error codes that retrying cannot fix.
var NonRetryableCodes = map[string]bool{
	"subscription_sharing_usage_limit_exceeded": true, "subscription_sharing_user_not_eligible": true,
	"subscription_sharing_unsupported_capability": true, "subscription_sharing_route_not_supported": true,
	"subscription_sharing_invalid_user": true, "chatpass_v2_scope_not_authorized": true,
	"chatpass_v2_invalid_authorization_context": true, "insufficient_quota": true,
	"quota_exceeded": true, "usage_limit_reached": true, "billing_hard_limit_reached": true, "invalid_api_key": true,
	"authentication_error": true, "permission_error": true, "invalid_request_error": true, "context_length_exceeded": true,
	"model_not_found": true, "content_policy_violation": true,
}

var unpairedRe = regexp.MustCompile("(?i)`tool_use` ids were found without `tool_result` blocks|No tool output found for function call|" +
	"must be followed by tool messages responding to each|number of function response parts|" +
	"not the same number of function calls and responses")

// Cancelled: the person stopped the turn.
type Cancelled struct{}

func (*Cancelled) Error() string { return "" }

// SessionBusy: another Freehand process is running a turn in this session directory.
type SessionBusy struct{ Msg string }

func (e *SessionBusy) Error() string { return e.Msg }

// ValueError is a Python ValueError raised by the loop itself.
type ValueError struct{ Msg string }

func (e *ValueError) Error() string { return e.Msg }

// ModelError: an API call that failed for good. Status 0: no answer at all (the connection, not the service).
// Cause: for Status 0, which kind of connection failure it was, in fixed words a host may show.
type ModelError struct {
	Status   int
	Body     string
	Code     string
	RetriedS float64
	Cause    string
}

// NewModelError is ModelError.__init__.
func NewModelError(status int, body string) *ModelError {
	return &ModelError{Status: status, Body: body, Code: auth.ErrorCode(body)}
}

func (e *ModelError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("HTTP %d: %s", e.Status, textutil.Prefix(e.Body, 2000))
	}
	return textutil.Prefix(e.Body, 2000)
}

var (
	reMsgRef  = regexp.MustCompile(`(?i)(?:messages|input)(?:\[\d+\]|\.\d+)`)
	reSchemaK = regexp.MustCompile(`(?i)` + bL + `(?:missing field|invalid type|unknown variant|unknown field)` + bR)
)

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// contentSchemaRef is re.search(r"\b(?:messages|input)(?:\[\d+\]|\.\d+)(?:\.content)?(?=\s|:|$)", message, re.I)
// (Go's RE2 has no lookahead and its \b is ASCII-only).
func contentSchemaRef(message string) bool {
	rs := []rune(message)
	for _, loc := range reMsgRef.FindAllStringIndex(message, -1) {
		start := len([]rune(message[:loc[0]]))
		if start > 0 && isWordRune(rs[start-1]) {
			continue
		}
		end := len([]rune(message[:loc[1]]))
		ok := func(i int) bool { return i >= len(rs) || pyx.IsSpace(rs[i]) || rs[i] == ':' }
		if ok(end) {
			return true
		}
		const suffix = ".content"
		if end+len(suffix) <= len(rs) && strings.EqualFold(string(rs[end:end+len(suffix)]), suffix) && ok(end+len(suffix)) {
			return true
		}
	}
	return false
}

// RejectsTranscriptEdit is ModelError.rejects_transcript_edit().
func (e *ModelError) RejectsTranscriptEdit() bool {
	if e.Status == 400 {
		return true
	}
	if e.Status == 422 {
		message := ErrorDetail(e.Body)
		return contentSchemaRef(message) && reSchemaK.MatchString(message)
	}
	if e.Status != 200 || (e.Code != "validation_error" && e.Code != "invalid_request_error") {
		return false
	}
	message := ErrorDetail(e.Body)
	return strings.Contains(strings.ToLower(message), "no tool call found for function call output") || unpairedRe.MatchString(message)
}

// Python's \b is Unicode-aware (a CJK or accented letter is a word character), Go's is ASCII-only: bL/bR spell a
// boundary before/after a keyword that starts/ends with a word character, consuming the neighbouring character.
const (
	notWord = `[^\p{L}\p{N}_]`
	bL      = `(?:^|` + notWord + `)`
	bR      = `(?:$|` + notWord + `)`
)

// \bimage data\b.*\b(?:...)\b: the text between the keywords starts and ends with a non-word character.
var imageInputRe = regexp.MustCompile(`(?i)input_image image_url normalization error|` + bL + `invalid_image(?:_[a-z]+)?` + bR + `|` +
	bL + `invalid image` + bR + `|` + bL + `image data[^\p{L}\p{N}_\n](?:.*[^\p{L}\p{N}_\n])?(?:invalid|valid image|decode)` + bR)

// ImageInputError is image_input_error().
func ImageInputError(body string) bool { return imageInputRe.MatchString(body) }

// pySpace is the character class of Python's \s for str patterns.
const pySpace = `[\t\n\v\f\r \x{1c}-\x{1f}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

var (
	reTitle   = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
	reTag     = regexp.MustCompile(`<[^>]+>`)
	reSpaces  = regexp.MustCompile(pySpace + `+`)
	reURLTail = regexp.MustCompile(`https?://[^` + pySpace[1:len(pySpace)-1] + `]+\n?$`) // \S+$: Python's $ also matches before a final newline
)

// ErrorDetail is error_detail(): the message inside a service's error body.
func ErrorDetail(body string) string {
	text := pyx.Strip(body)
	var data any
	if v, err := jsonx.Unmarshal(text); err == nil {
		data = v
	}
	if l, ok := data.([]any); ok && len(l) > 0 {
		data = l[0]
	}
	if d, ok := data.(*jsonx.Object); ok {
		inner := any(d)
		if v, has := d.Get("error"); has {
			inner = v
		}
		if s, ok := inner.(string); ok {
			return innermost(s)
		}
		if io, ok := inner.(*jsonx.Object); ok {
			for _, key := range []string{"message", "detail", "error_description"} {
				if s, ok := get(io, key).(string); ok && pyx.Strip(s) != "" {
					return innermost(s)
				}
			}
		}
		if s, ok := get(d, "detail").(string); ok {
			return innermost(s)
		}
	}
	if m := reTitle.FindStringSubmatch(text); m != nil {
		return textutil.Prefix(pyx.Strip(m[1]), 200)
	}
	text = pyx.Strip(reSpaces.ReplaceAllString(reTag.ReplaceAllString(text, " "), " "))
	if t := textutil.Prefix(text, 400); t != "" {
		return t
	}
	return "no details"
}

func innermost(message string) string {
	if start := strings.Index(message, "{"); start >= 0 {
		if inner, _, err := jsonx.RawDecode(message[start:]); err == nil {
			switch inner.(type) {
			case *jsonx.Object, []any:
				deeper := ErrorDetail(dumpsASCII(inner))
				if deeper != "no details" && !strings.HasPrefix(deeper, "{") {
					return deeper
				}
			}
		}
	}
	return textutil.Prefix(pyx.Strip(reSpaces.ReplaceAllString(message, " ")), 400)
}

// RetryDelay is retry_delay(attempt): uncapped exponential backoff with jitter.
func RetryDelay(attempt int) float64 { return retryDelayAt(attempt, rand.Float64()) }

// retryDelayAt is retry_delay with random.uniform(0.9, 1.1) = 0.9 + (1.1-0.9)*r.
func retryDelayAt(attempt int, r float64) float64 {
	n := attempt
	if n > 32 {
		n = 32
	}
	lo, hi := 0.9, 1.1 // runtime values: Python subtracts the doubles, a Go constant expression would be exact
	jitter := lo + float64((hi-lo)*r)
	return float64(RetryDelayS*float64(uint64(1)<<uint(n))) * jitter
}

// ---- Python's exception classes for transport failures ------------------------------------------------------ //

// netError is one transport failure with the Python class flags the retry ladder asks about.
type netError struct {
	err         error
	pyName      string // class name of the exception (the reason's, for a URLError)
	urlError    bool   // wrapped by urllib in URLError (a failure before the response started)
	timeout     bool   // TimeoutError / socket.timeout
	connection  bool   // ConnectionError subclass, or socket.gaierror
	refused     bool   // ConnectionRefusedError
	gai         bool   // socket.gaierror
	httpExc     bool   // http.client.HTTPException
	ssl         bool   // ssl.SSLError
	sslVerify   bool   // ssl.SSLCertVerificationError
	netErrno    bool   // errno in (ENETDOWN, ENETUNREACH, EHOSTUNREACH)
	stalled     bool   // StreamStalled
	interrupted bool
	msg         string // str(exc)
	reason      string // str(exc.reason) for a URLError
}

func (n *netError) Error() string { return n.msg }
func (n *netError) Unwrap() error { return n.err }

// classify maps a Go transport error to its Python class; nil when it is not an OSError there. started: the
// response had started (urllib raises the raw exception from the read, not URLError).
func classify(err error, started bool) *netError {
	if err == nil {
		return nil
	}
	var ne *netError
	if errors.As(err, &ne) {
		return ne
	}
	n := &netError{err: err, msg: err.Error(), reason: err.Error()}
	n.urlError = !started
	var stalled *common.StreamStalled
	var stalledC *chat.StreamStalled
	var stalledA *anthropic.StreamStalled
	var errno syscall.Errno
	var dns *net.DNSError
	var cv *tls.CertificateVerificationError
	var uk x509.UnknownAuthorityError
	var hn x509.HostnameError
	var ci x509.CertificateInvalidError
	var nerr net.Error
	switch {
	case errors.As(err, &stalled) || errors.As(err, &stalledC) || errors.As(err, &stalledA):
		n.timeout, n.stalled, n.urlError, n.pyName = true, true, false, "StreamStalled"
	case errors.As(err, &cv) || errors.As(err, &uk) || errors.As(err, &hn) || errors.As(err, &ci):
		n.ssl, n.sslVerify, n.pyName = true, true, "SSLCertVerificationError"
	case errors.As(err, &dns):
		n.gai, n.connection, n.pyName = true, true, "gaierror"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded):
		n.timeout, n.pyName = true, "TimeoutError"
	case errors.As(err, &errno):
		switch errno {
		case syscall.ECONNREFUSED:
			n.connection, n.refused, n.pyName = true, true, "ConnectionRefusedError"
		case syscall.ECONNRESET:
			n.connection, n.pyName = true, "ConnectionResetError"
		case syscall.ECONNABORTED:
			n.connection, n.pyName = true, "ConnectionAbortedError"
		case syscall.EPIPE:
			n.connection, n.pyName = true, "BrokenPipeError"
		case syscall.ENETDOWN, syscall.ENETUNREACH, syscall.EHOSTUNREACH:
			n.netErrno, n.pyName = true, "OSError"
		case syscall.ETIMEDOUT:
			n.timeout, n.pyName = true, "TimeoutError"
		default:
			n.pyName = "OSError"
		}
	case errors.Is(err, io.EOF) && !started:
		n.connection, n.pyName, n.msg = true, "RemoteDisconnected", "Remote end closed connection without response"
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		n.httpExc, n.urlError, n.pyName = true, false, "IncompleteRead"
	case errors.As(err, &nerr) && nerr.Timeout():
		n.timeout, n.pyName = true, "TimeoutError"
	case strings.HasPrefix(err.Error(), "tls:") || strings.Contains(err.Error(), "tls: ") || strings.Contains(err.Error(), "x509:"):
		n.ssl, n.pyName = true, "SSLError"
	case isAnthropicTimeout(err):
		n.timeout, n.urlError, n.pyName = true, false, "TimeoutError"
	case isAnthropicConn(err):
		n.connection, n.urlError, n.pyName = true, false, "ConnectionError"
	default:
		var ue *url.Error
		var pe *os.PathError
		switch {
		case errors.As(err, &ue):
			n.pyName = "OSError"
		case errors.As(err, &pe):
			n.pyName = "OSError"
			n.urlError = false
		case errors.As(err, &nerr):
			n.pyName = "OSError"
		default:
			return nil
		}
	}
	if n.stalled || n.timeout && !n.urlError {
		n.urlError = false
	}
	return n
}

func isAnthropicTimeout(err error) bool { var t *anthropic.TimeoutError; return errors.As(err, &t) }
func isAnthropicConn(err error) bool    { var t *anthropic.ConnectionError; return errors.As(err, &t) }

// connectionFailure is connection_failure(exc).
func (n *netError) connectionFailure() bool { return n.connection || n.gai || n.netErrno }

// networkError is network_error(exc).
func (n *netError) networkError() bool {
	return n.connectionFailure() || n.urlError || n.timeout || n.httpExc || n.ssl
}

// connectionProblem is _connection_problem(exc): what went wrong with a connection, in words.
func connectionProblem(err error, started bool) string {
	if err == nil {
		return "no answer"
	}
	var si *common.StreamInterrupted
	var sic *chat.StreamInterrupted
	var sia *anthropic.StreamInterrupted
	if errors.As(err, &si) || errors.As(err, &sic) || errors.As(err, &sia) {
		return "the connection was cut before the reply was finished"
	}
	n := classify(err, started)
	if n == nil {
		return err.Error()
	}
	if n.stalled {
		return "the service did not answer in time (" + n.msg + ")"
	}
	if n.timeout && !n.urlError {
		return "the service did not answer in time"
	}
	if n.urlError {
		switch {
		case n.refused:
			return "the connection was refused (is the service running at that address?)"
		case n.gai:
			return "the service's address could not be found (DNS); check the network or api_base"
		case n.timeout:
			return "the service did not answer in time"
		}
		return "could not reach the service: " + reasonText(n)
	}
	if n.connection || n.httpExc {
		if n.msg != "" {
			return "the connection failed (" + n.pyName + ": " + n.msg + ")"
		}
		return "the connection failed"
	}
	return n.msg
}

// connectionCause names the kind of connection failure in fixed words, or "" when the kind is unknown.
// Because: connectionProblem quotes the transport error, which can carry an address or account detail.
func connectionCause(err error, started bool) string {
	var si *common.StreamInterrupted
	var sic *chat.StreamInterrupted
	var sia *anthropic.StreamInterrupted
	var ae *auth.AuthError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &si) || errors.As(err, &sic) || errors.As(err, &sia):
		return "cut before the reply finished"
	case errors.As(err, &ae):
		return "sign-in refresh failed"
	}
	n := classify(err, started)
	switch {
	case n == nil:
		return ""
	case n.stalled:
		return "the reply stalled"
	case n.timeout:
		return "no answer in time"
	case n.refused:
		return "connection refused"
	case n.gai:
		return "address not found (DNS)"
	case n.ssl:
		return "secure connection (TLS) failed"
	case n.netErrno:
		return "network unreachable"
	case n.httpExc:
		return "cut before the reply finished"
	case n.pyName == "RemoteDisconnected":
		return "closed without a reply"
	case n.connection:
		return "connection dropped"
	}
	return ""
}

func reasonText(n *netError) string {
	if n.urlError {
		return n.reason
	}
	return n.msg
}

// refusedHere is refused_here(exc, api_base).
func refusedHere(err error, apiBase any) bool {
	n := classify(err, false)
	low := strings.ToLower(err.Error())
	refused := (n != nil && n.refused) || strings.Contains(low, "connection refused") || strings.Contains(low, "errno 61") ||
		strings.Contains(low, "errno 111")
	if !refused {
		return false
	}
	host := hostOf(apiBase)
	return host == "localhost" || host == "::1" || host == "0.0.0.0" || strings.HasPrefix(host, "127.")
}

// hostOf is (urlparse(str(base or "")).hostname or "").lower().
func hostOf(base any) string {
	s := ""
	if truthy(base) {
		s = str(base)
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// ---- provider error normalisation --------------------------------------------------------------------------- //

// normalize turns the provider packages' own error types into the common ones, so the ladder switches on one set.
func normalize(err error) error {
	var hc *chat.HTTPStatusError
	var ha *anthropic.HTTPStatusError
	var sfc *chat.StreamFailure
	var sic *chat.StreamInterrupted
	var sia *anthropic.StreamInterrupted
	var va *anthropic.ValueError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &hc):
		return &common.HTTPStatusError{Status: hc.Status, Body: hc.Body, RetryAfter: hc.RetryAfter}
	case errors.As(err, &ha):
		return &common.HTTPStatusError{Status: ha.Status, Body: ha.Body, RetryAfter: ha.RetryAfter}
	case errors.As(err, &sfc):
		return common.NewStreamFailure(sfc.Code, sfc.Body, sfc.RetryAfter)
	case errors.As(err, &sic):
		return &common.StreamInterrupted{Msg: sic.Msg}
	case errors.As(err, &sia):
		return &common.StreamInterrupted{Msg: sia.Msg}
	case errors.As(err, &va):
		return &ValueError{va.Msg}
	}
	return err
}

// pyClassName is type(exc).__name__ as far as the trace records it.
func pyClassName(err error) string {
	switch e := err.(type) {
	case *common.HTTPStatusError:
		return "HTTPStatusError"
	case *common.StreamFailure:
		return "StreamFailure"
	case *common.StreamInterrupted:
		return "StreamInterrupted"
	case *common.StreamStalled:
		return "StreamStalled"
	case *Cancelled:
		return "Cancelled"
	case *ModelError:
		return "ModelError"
	case *auth.NeedLogin:
		return "NeedLogin"
	case *auth.AuthError:
		return "AuthError"
	case *ValueError:
		return "ValueError"
	case *netError:
		if e.urlError {
			return "URLError"
		}
		return e.pyName
	}
	if isJSONError(err) {
		return "JSONDecodeError"
	}
	var fe *os.PathError
	if errors.As(err, &fe) {
		var en syscall.Errno
		if errors.As(fe.Err, &en) {
			return pyx.OSErrorClass(en)
		}
	}
	if n := classify(err, false); n != nil {
		if n.urlError {
			return "URLError"
		}
		return n.pyName
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return "OSError"
	}
	if pe, ok := err.(*pyx.Error); ok {
		return pe.Type
	}
	return "Exception"
}

// errBody is str(getattr(exc, "body", None) or exc).
func errBody(err error) string {
	switch e := err.(type) {
	case *common.HTTPStatusError:
		if e.Body != "" {
			return e.Body
		}
	case *common.StreamFailure:
		if e.Body != "" {
			return e.Body
		}
	case *ModelError:
		if e.Body != "" {
			return e.Body
		}
	}
	return err.Error()
}

// errStatus is getattr(exc, "status", None); -1 when absent.
func errStatus(err error) (int, bool) {
	switch e := err.(type) {
	case *common.HTTPStatusError:
		return e.Status, true
	case *ModelError:
		return e.Status, true
	}
	return 0, false
}

// isOSError: the exception is one `except OSError` would catch (compaction's handler).
func isOSError(err error) bool { return classify(err, false) != nil }

// overflow is compaction.overflow(exc) for a failed call.
func overflow(status int, code, body string) bool { return compaction.Overflow(status, code, body) }

var _ = math.Pi
