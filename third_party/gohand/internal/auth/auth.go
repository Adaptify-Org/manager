// Package auth is the Go port of Freehand's auth.py: Sign in with ChatGPT (OAuth PKCE against OpenAI's dynamic
// agent client, refresh with a cross-process lock, revocation on logout), the saved API keys in auth.json, and the
// Google Application Default Credentials access token used for Vertex AI.
//
// Credentials live in $FREEHAND_HOME/auth.json (default ~/.freehand), written atomically with mode 0600.
// Tokens are never logged or printed.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Obj is an ordered JSON object.
type Obj = *jsonx.Object

// Version is freehand.__version__ as it appears in the User-Agent.
var Version = "0.1.5"

func userAgent() string {
	if Version != "" {
		return "freehand/" + Version
	}
	return "freehand"
}

const (
	AgentName       = "Freehand"
	DynamicClientID = "dynamic_agent_client"
	Resource        = "https://api.openai.com/v1"
	PlanScope       = "chatgpt.tokens.use.direct"
	Scope           = "openid profile email offline_access resource.invoke " + PlanScope
	CallbackPath    = "/auth/callback"
	DefaultPort     = 1455
	UsageURL        = "https://chatgpt.com/settings/usage"
	RefreshMarginS  = 300
)

// TerminalRefreshErrors are the refresh errors after which the token set is unusable.
var TerminalRefreshErrors = map[string]bool{"invalid_grant": true, "invalid_refresh_token": true, "token_expired": true,
	"refresh_token_expired": true, "refresh_token_invalidated": true, "refresh_token_reused": true}

// AuthError is a sign-in or refresh problem; temporary unless it is a NeedLogin.
type AuthError struct{ Msg string }

func (e *AuthError) Error() string { return e.Msg }

// NeedLogin: no usable credentials, the user has to run `freehand login`.
type NeedLogin struct{ Msg string }

func (e *NeedLogin) Error() string { return e.Msg }

// HTTPError is a non-2xx answer (urllib.error.HTTPError).
type HTTPError struct {
	Code int
	Body []byte
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("HTTP Error %d: %s", e.Code, http.StatusText(e.Code))
}

// URLError is a failure to reach the server (urllib.error.URLError).
type URLError struct{ Err error }

func (e *URLError) Error() string { return "<urlopen error " + e.Err.Error() + ">" }
func (e *URLError) Unwrap() error { return e.Err }

// Hooks for tests; they default to the real thing.
var (
	Now        = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }
	Sleep      = time.Sleep
	TokenBytes = func(n int) []byte {
		b := make([]byte, n)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		return b
	}
	NewUUID = func() string {
		b := TokenBytes(16)
		b[6] = b[6]&0x0f | 0x40
		b[8] = b[8]&0x3f | 0x80
		return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	}
	// SaveTime formats saved_at (strftime("%Y-%m-%dT%H:%M:%SZ", gmtime())).
	SaveTime = func() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }
)

var privateHomes sync.Map

// Home is $FREEHAND_HOME (default ~/.freehand), kept private to its owner (0700) like ~/.ssh.
func Home() string {
	path := os.Getenv("FREEHAND_HOME")
	if path == "" {
		path = filepath.Join(pyHome(), ".freehand")
	}
	if _, loaded := privateHomes.LoadOrStore(path, true); !loaded {
		_ = os.MkdirAll(path, 0o700)
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
			if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) == os.Getuid() {
				_ = os.Chmod(path, 0o700)
			}
		}
	}
	return path
}

// pyHome is Path.home(): os.path.expanduser("~"). $HOME when set (even empty: "/"), else the passwd entry's directory.
func pyHome() string {
	if h, ok := os.LookupEnv("HOME"); ok {
		h = strings.TrimRight(h, "/")
		if h == "" {
			return "/"
		}
		return h
	}
	if u, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && u.HomeDir != "" {
		return strings.TrimRight(u.HomeDir, "/")
	}
	return ""
}

// AuthBase is the OpenAI auth server (overridable with FREEHAND_AUTH_BASE for tests).
func AuthBase() string {
	b := os.Getenv("FREEHAND_AUTH_BASE")
	if b == "" {
		b = "https://auth.openai.com"
	}
	return strings.TrimRight(b, "/")
}

// B64URL is unpadded URL-safe base64.
func B64URL(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

// tokenURLSafe is secrets.token_urlsafe(n).
func tokenURLSafe(n int) string { return B64URL(TokenBytes(n)) }

// JWTClaims decodes the payload of a JWT without verifying it.
func JWTClaims(token string) (Obj, error) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil, &AuthError{"malformed ID token (list index out of range)"}
	}
	payload := parts[1]
	var clean []byte
	for i := 0; i < len(payload); i++ {
		c := payload[i]
		switch {
		case c == '-':
			clean = append(clean, '+')
		case c == '_':
			clean = append(clean, '/')
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
			clean = append(clean, c)
		}
	}
	if len(clean)%4 == 1 {
		return nil, &AuthError{"malformed ID token (Incorrect padding)"}
	}
	raw, err := base64.RawStdEncoding.DecodeString(string(clean))
	if err != nil {
		raw, err = base64.RawStdEncoding.WithPadding(base64.NoPadding).DecodeString(strings.TrimRight(string(clean), "="))
		if err != nil {
			return nil, &AuthError{"malformed ID token (" + err.Error() + ")"}
		}
	}
	v, err := jsonx.UnmarshalBytes(raw)
	if err != nil {
		return nil, &AuthError{"malformed ID token (" + err.Error() + ")"}
	}
	o, ok := v.(*jsonx.Object)
	if !ok {
		return nil, &AuthError{"malformed ID token (not an object)"}
	}
	return o, nil
}

func get(v any, k string) any {
	if o, ok := v.(*jsonx.Object); ok {
		x, _ := o.Get(k)
		return x
	}
	return nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int64:
		return x != 0
	case float64:
		return x != 0
	case *big.Int:
		return x.Sign() != 0
	case []any:
		return len(x) > 0
	case *jsonx.Object:
		return x.Len() > 0
	}
	return true
}

// toFloat is float(v or 0).
func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(x).Float64()
		return f, true
	case string:
		if x == "" {
			return 0, true
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return jsonx.FloatRepr(x, false)
	}
	return fmt.Sprint(v)
}

// ErrorCode is the error code of an OAuth/API error body, "" when there is none.
func ErrorCode(body string) string {
	v, err := jsonx.Unmarshal(body)
	if err != nil {
		return ""
	}
	data, ok := v.(*jsonx.Object)
	if !ok {
		return ""
	}
	e, _ := data.Get("error")
	if eo, ok := e.(*jsonx.Object); ok {
		if c := get(eo, "code"); truthy(c) {
			return str(c)
		}
		if c := get(eo, "type"); truthy(c) {
			return str(c)
		}
		return ""
	}
	if s, ok := e.(string); ok {
		return s
	}
	if c := get(data, "code"); c != nil {
		return str(c)
	}
	return ""
}

// Field is one form field; forms keep their order.
type Field struct{ K, V string }

// Encode is urllib.parse.urlencode(fields).
func Encode(fields []Field) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = url.QueryEscape(f.K) + "=" + url.QueryEscape(f.V)
	}
	return strings.Join(parts, "&")
}

func client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{Proxy: common.ProxyFromEnv, DisableKeepAlives: true}}
}

func fetch(req *http.Request, timeout time.Duration) ([]byte, error) {
	resp, err := client(timeout).Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, &TimeoutError{}
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, &URLError{err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, &TimeoutError{}
		}
		return nil, &URLError{err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &HTTPError{Code: resp.StatusCode, Body: raw}
	}
	return raw, nil
}

// TimeoutError is Python's TimeoutError.
type TimeoutError struct{}

func (*TimeoutError) Error() string { return "timed out" }

// PostForm POSTs a form and returns the JSON object ({} for an empty body).
func PostForm(u string, fields []Field, timeout time.Duration) (Obj, error) {
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(Encode(fields)))
	if err != nil {
		return nil, &URLError{err}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent())
	raw, err := fetch(req, timeout)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return jsonx.NewObject(), nil
	}
	v, err := jsonx.UnmarshalBytes(raw)
	if err != nil {
		return nil, &JSONError{err}
	}
	o, _ := v.(*jsonx.Object)
	if o == nil {
		o = jsonx.NewObject()
	}
	return o, nil
}

// JSONError is a ValueError from decoding a reply.
type JSONError struct{ Err error }

func (e *JSONError) Error() string { return e.Err.Error() }

// GetJSON GETs a JSON document.
func GetJSON(u, token string, timeout time.Duration) (any, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, &URLError{err}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	raw, err := fetch(req, timeout)
	if err != nil {
		return nil, err
	}
	v, err := jsonx.UnmarshalBytes(raw)
	if err != nil {
		return nil, &JSONError{err}
	}
	return v, nil
}

func decodeReplace(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

func sha256sum(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

func newGet(u string, h map[string]string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range h {
		req.Header.Set(k, v)
	}
	return req, nil
}
