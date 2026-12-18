package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Store is auth.json: {"active": <subject>, "accounts": {<subject>: record}}, plus a stable per-install host ID.
type Store struct {
	// Preserve a Manager registration on a rejected refresh, but never
	// preserve its bearer tokens or treat it as an active login.
	Manager bool
	Root    string
	Path    string
}

// NewStore opens the store under root, or under Home() when root is empty.
func NewStore(root string) *Store {
	if root == "" {
		root = Home()
	}
	return &Store{Root: root, Path: filepath.Join(root, "auth.json")}
}

// Load reads auth.json with "active" and "accounts" defaulted.
func (s *Store) Load() (Obj, error) {
	var data Obj
	raw, err := os.ReadFile(s.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		data = jsonx.NewObject()
	case err != nil:
		return nil, err
	default:
		v, err := jsonx.UnmarshalBytes(raw)
		if err != nil {
			return nil, &JSONError{err}
		}
		o, ok := v.(*jsonx.Object)
		if !ok {
			return nil, &JSONError{errors.New("auth.json is not an object")}
		}
		data = o
	}
	if _, ok := data.Get("active"); !ok {
		data.Set("active", nil)
	}
	if _, ok := data.Get("accounts"); !ok {
		data.Set("accounts", jsonx.NewObject())
	}
	return data, nil
}

func (s *Store) writePrivate(path, text string) error {
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Root, ".auth-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// Save writes auth.json (json.dumps(indent=1) + newline).
func (s *Store) Save(data Obj) error {
	text, err := jsonx.Marshal(data, jsonx.Indent1ASCII)
	if err != nil {
		return err
	}
	return s.writePrivate(s.Path, text+"\n")
}

// HostID is the opaque, stable, per-install ID (urn:uuid form), created once before the first sign-in.
func (s *Store) HostID() (string, error) {
	path := filepath.Join(s.Root, "host_id")
	if raw, err := os.ReadFile(path); err == nil {
		v := trimSpace(string(raw))
		if len(v) >= 9 && v[:9] == "urn:uuid:" {
			return v, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	v := "urn:uuid:" + NewUUID()
	return v, s.writePrivate(path, v+"\n")
}

func trimSpace(s string) string {
	i, j := 0, len(s)
	for i < j && isSpace(s[i]) {
		i++
	}
	for j > i && isSpace(s[j-1]) {
		j--
	}
	return s[i:j]
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

func activeOf(data Obj) Obj {
	a := get(data, "active")
	if !truthy(a) {
		return nil
	}
	if k, ok := a.(string); ok {
		if o, ok := get(get(data, "accounts"), k).(*jsonx.Object); ok {
			return o
		}
	}
	return nil
}

// Active is the active account record, or nil.
func (s *Store) Active() (Obj, error) {
	data, err := s.Load()
	if err != nil {
		return nil, err
	}
	return activeOf(data), nil
}

// HasLogin reports whether the active account has a refresh token and plan usage.
func (s *Store) HasLogin() (bool, error) {
	a, err := s.Active()
	if err != nil {
		return false, err
	}
	return a != nil && truthy(get(a, "refresh_token")) && truthy(get(a, "plan_usage")), nil
}

// APIKeys are the keys saved with `freehand login <provider>`, each under the name of the environment variable it
// stands in for. Errors read as no keys.
func (s *Store) APIKeys() Obj {
	out := jsonx.NewObject()
	data, err := s.Load()
	if err != nil {
		return out
	}
	keys, ok := get(data, "api_keys").(*jsonx.Object)
	if !ok {
		return out
	}
	keys.Each(func(k string, v any) bool {
		if sv, ok := v.(string); ok && sv != "" {
			out.Set(k, sv)
		}
		return true
	})
	return out
}

// SetAPIKey saves a key under name, or removes it when value is nil. Returns whether anything changed.
func (s *Store) SetAPIKey(name string, value *string) (bool, error) {
	var changed bool
	err := s.locked(func() error {
		data, err := s.Load()
		if err != nil {
			return err
		}
		keys, ok := get(data, "api_keys").(*jsonx.Object)
		if !ok {
			keys = jsonx.NewObject()
		}
		_, present := keys.Get(name)
		if value == nil && !present {
			return nil
		}
		if value == nil {
			keys.Delete(name)
		} else {
			keys.Set(name, *value)
		}
		data.Set("api_keys", keys)
		changed = true
		return s.Save(data)
	})
	return changed, err
}

// locked serializes refreshes across processes: refresh tokens rotate, and a race invalidates one of them.
func (s *Store) locked(f func() error) error {
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(s.Root, "auth.lock"), os.O_WRONLY|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return f()
}

func needChatGPT() error { return &NeedLogin{"not signed in with ChatGPT; run `freehand login`"} }

// AccessToken is a valid access token for the active account, refreshing it when it is near expiry (or forced).
func (s *Store) AccessToken(forceRefresh bool, timeout time.Duration) (string, error) {
	acct, err := s.Active()
	if err != nil {
		return "", err
	}
	if acct == nil || !truthy(get(acct, "refresh_token")) {
		return "", needChatGPT()
	}
	exp, _ := toFloat(get(acct, "expires_at"))
	if !forceRefresh && exp-RefreshMarginS > Now() {
		return str(get(acct, "access_token")), nil
	}
	seen := get(acct, "access_token")
	var token string
	err = s.locked(func() error {
		data, err := s.Load() // another process may have refreshed while we waited
		if err != nil {
			return err
		}
		acct := activeOf(data)
		if acct == nil || !truthy(get(acct, "refresh_token")) {
			return needChatGPT()
		}
		exp, _ := toFloat(get(acct, "expires_at"))
		fresh := exp-RefreshMarginS > Now()
		if fresh && (!forceRefresh || get(acct, "access_token") != seen) {
			token = str(get(acct, "access_token"))
			return nil
		}
		resp, err := PostForm(AuthBase()+"/api/accounts/oauth/token", []Field{
			{"grant_type", "refresh_token"}, {"client_id", str(get(acct, "client_id"))},
			{"refresh_token", str(get(acct, "refresh_token"))}, {"resource", Resource}}, timeout) // no scope: keep the grant
		if err != nil {
			var he *HTTPError
			var te *TimeoutError
			var ue *URLError
			var je *JSONError
			switch {
			case errors.As(err, &he):
				code := ErrorCode(decodeReplace(he.Body))
				if TerminalRefreshErrors[code] {
					clearTokens(acct)
					if s.Manager {
						acct.Set("manager_renewal", true)
					}
					if err := s.Save(data); err != nil {
						return err
					}
					return &NeedLogin{"the ChatGPT sign-in is no longer valid (" + code + "); run `freehand login`"}
				}
				if code == "" {
					code = "no error code"
				}
				return &AuthError{"token refresh failed (HTTP " + strconv.Itoa(he.Code) + ", " + code + ")"}
			case errors.As(err, &te):
				return &AuthError{"token refresh failed (TimeoutError)"}
			case errors.As(err, &ue):
				return &AuthError{"token refresh failed (URLError)"}
			case errors.As(err, &je):
				return &AuthError{"token refresh failed (JSONDecodeError)"}
			}
			return err
		}
		if err := applyTokenResponse(acct, resp); err != nil {
			return err
		}
		if err := s.Save(data); err != nil {
			return err
		}
		token = str(get(acct, "access_token"))
		return nil
	})
	return token, err
}

func clearTokens(acct Obj) {
	for _, k := range []string{"access_token", "refresh_token", "id_token", "expires_at"} {
		acct.Delete(k)
	}
}

// ApplyTokenResponse replaces access token, expiry, scopes and (rotated) refresh token together.
func ApplyTokenResponse(acct, token Obj) error { return applyTokenResponse(acct, token) }

func applyTokenResponse(acct, token Obj) error {
	for _, f := range []string{"access_token", "refresh_token", "expires_in"} {
		if !truthy(get(token, f)) {
			return &AuthError{"token response is missing " + f}
		}
	}
	var scopes []any
	if sc := get(token, "scope"); truthy(sc) {
		for _, w := range splitFields(str(sc)) {
			scopes = append(scopes, w)
		}
	}
	if len(scopes) == 0 {
		if old, ok := get(acct, "scopes").([]any); ok && len(old) > 0 {
			scopes = old
		}
	}
	if scopes == nil {
		scopes = []any{}
	}
	tokenType := "Bearer"
	if tt := get(token, "token_type"); truthy(tt) {
		tokenType = str(tt)
	}
	ei, ok := toFloat(get(token, "expires_in"))
	if !ok {
		return &ValueError{"could not convert string to float: " + str(get(token, "expires_in"))}
	}
	plan := false
	for _, sc := range scopes {
		if sc == PlanScope {
			plan = true
		}
	}
	acct.Set("access_token", get(token, "access_token"))
	acct.Set("refresh_token", get(token, "refresh_token"))
	acct.Set("token_type", tokenType)
	acct.Set("expires_at", Now()+ei)
	acct.Set("scopes", scopes)
	acct.Set("plan_usage", plan)
	acct.Set("saved_at", SaveTime())
	if truthy(get(token, "id_token")) {
		acct.Set("id_token", get(token, "id_token"))
	}
	return nil
}

// ValueError is Python's ValueError.
type ValueError struct{ Msg string }

func (e *ValueError) Error() string { return e.Msg }

func splitFields(s string) []string {
	var out []string
	start := -1
	for i := 0; i <= len(s); i++ {
		if i == len(s) || isSpace(s[i]) {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	return out
}

// StoredAPIKey is the key saved under name with `freehand login <provider>` (providers.api_key's fallback).
func StoredAPIKey(name string) string {
	defer func() { _ = recover() }()
	if v, ok := NewStore("").APIKeys().Get(name); ok {
		return v.(string)
	}
	return ""
}
