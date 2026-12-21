package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// callback is the loopback listener for the browser redirect. It is started before the browser opens.
type callback struct {
	state  string
	name   string
	srv    *http.Server
	port   int
	once   sync.Once
	done   chan struct{}
	result map[string]string
}

func newCallback(state string, port int, name string) (*callback, error) {
	cb := &callback{state: state, name: name, done: make(chan struct{})}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if port == 0 {
			return nil, err
		}
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil { // only the port may vary
			return nil, err
		}
	}
	cb.port = ln.Addr().(*net.TCPAddr).Port
	cb.srv = &http.Server{Handler: http.HandlerFunc(cb.handle)}
	go cb.srv.Serve(ln)
	return cb, nil
}

func (cb *callback) page(w http.ResponseWriter, status int, text string) {
	body := "<!doctype html><meta charset=utf-8><title>" + cb.name + "</title>" +
		"<body style='font-family:system-ui;padding:3em'><p>" + text + "</p></body>"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	w.Write([]byte(body))
}

func (cb *callback) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Unsupported method ('"+r.Method+"')", http.StatusNotImplemented)
		return
	}
	u, err := url.ParseRequestURI(r.RequestURI)
	if err != nil || u.Path != CallbackPath {
		cb.page(w, 404, "Not found.")
		return
	}
	q := map[string]string{}
	vals, _ := url.ParseQuery(u.RawQuery)
	for k, v := range vals { // parse_qs drops blank values; the first value of a key counts
		for _, x := range v {
			if x != "" {
				q[k] = x
				break
			}
		}
	}
	if q["state"] != cb.state { // validate state before anything else
		cb.page(w, 400, "This sign-in link does not match the pending "+cb.name+" sign-in.")
		return
	}
	switch {
	case q["error"] != "":
		cb.page(w, 400, "ChatGPT was not connected. You can close this window.")
	case q["code"] == "":
		cb.page(w, 400, "The callback did not contain an authorization code.")
		q = map[string]string{"error": "missing_code"}
	default:
		cb.page(w, 200, "Signed in. You can close this window and return to the terminal.")
	}
	cb.once.Do(func() { cb.result = q })
	select {
	case <-cb.done:
	default:
		close(cb.done)
	}
}

func (cb *callback) redirectURI() string {
	return "http://127.0.0.1:" + strconv.Itoa(cb.port) + CallbackPath // 127.0.0.1, never localhost
}

func (cb *callback) close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cb.srv.Shutdown(ctx)
}

// CheckIDToken validates the ID token's claims. It comes straight from the token endpoint over TLS, which OpenID
// Connect Core (3.1.3.7) accepts in place of checking the signature.
func CheckIDToken(idToken, clientID, nonce string) (Obj, error) {
	claims, err := JWTClaims(idToken)
	if err != nil {
		return nil, err
	}
	aud := get(claims, "aud")
	if get(claims, "iss") != AuthBase() {
		return nil, &AuthError{"ID token issuer does not match"}
	}
	auds, ok := aud.([]any)
	if !ok {
		auds = []any{aud}
	}
	found := false
	for _, a := range auds {
		found = found || a == clientID
	}
	if !found {
		return nil, &AuthError{"ID token audience does not match the issued client ID"}
	}
	exp, ok := toFloat(get(claims, "exp"))
	if !ok {
		return nil, &ValueError{"could not convert exp to float"}
	}
	if exp < Now()-60 {
		return nil, &AuthError{"ID token has expired"}
	}
	if get(claims, "nonce") != nonce {
		return nil, &AuthError{"ID token nonce does not match this sign-in"}
	}
	if !truthy(get(claims, "sub")) {
		return nil, &AuthError{"ID token has no subject"}
	}
	return claims, nil
}

// LoginOptions are the keyword arguments of login().
type LoginOptions struct {
	Manager     bool // Register the embedded host under its own name.
	NewAccount  bool
	Port        int
	OpenBrowser func(url string) // nil: the system browser
	Notify      func(msg string) // nil: print
	Timeout     time.Duration    // 0: 600 s
}

// DefaultOptions are login()'s defaults.
func DefaultOptions() LoginOptions { return LoginOptions{Port: DefaultPort} }

func openSystemBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
}

// Login runs the browser sign-in. Returns (account record, first sign-in).
func Login(store *Store, o LoginOptions) (Obj, bool, error) {
	hostID, err := store.HostID()
	if err != nil {
		return nil, false, err
	}
	var existing Obj
	if !o.NewAccount {
		if existing, err = store.Active(); err != nil {
			return nil, false, err
		}
	}
	reauth := existing != nil && truthy(get(existing, "client_id"))
	clientID := DynamicClientID
	if reauth {
		clientID = str(get(existing, "client_id"))
	}
	verifier := B64URL(TokenBytes(32))
	state, nonce := tokenURLSafe(32), tokenURLSafe(32)
	name := AgentName
	if o.Manager {
		name = "Manager"
	}
	cb, err := newCallback(state, o.Port, name)
	if err != nil {
		return nil, false, err
	}
	var result map[string]string
	func() {
		defer cb.close()
		fields := []Field{{"client_id", clientID}, {"response_type", "code"}, {"redirect_uri", cb.redirectURI()},
			{"scope", Scope}, {"resource", Resource}, {"state", state}, {"nonce", nonce},
			{"code_challenge", B64URL(sha256sum(verifier))}, {"code_challenge_method", "S256"}, {"ext_agent_host_id", hostID}}
		if reauth {
			if truthy(get(existing, "email")) {
				fields = append(fields, Field{"login_hint", str(get(existing, "email"))})
			}
		} else {
			fields = append(fields, Field{"agent_name_hint", name}) // first registration only
		}
		u := AuthBase() + "/api/accounts/authorize?" + Encode(fields)
		msg := "Continue with ChatGPT in your browser. If it does not open, visit:\n" + u
		if o.Notify != nil {
			o.Notify(msg)
		} else {
			fmt.Println(msg)
		}
		if o.OpenBrowser != nil {
			o.OpenBrowser(u)
		} else {
			openSystemBrowser(u)
		}
		timeout := o.Timeout
		if timeout == 0 {
			timeout = 600 * time.Second
		}
		select {
		case <-cb.done:
			result = cb.result
		case <-time.After(timeout):
			err = &AuthError{"timed out waiting for the browser sign-in"}
		}
	}()
	if err != nil {
		return nil, false, err
	}
	if e := result["error"]; e != "" {
		return nil, false, &AuthError{"ChatGPT sign-in was not completed (" + e + ")"}
	}
	issued := result["client_id"]
	if reauth {
		if issued != "" && issued != clientID {
			return nil, false, &AuthError{"the callback returned a different client ID than this registration; not saved"}
		}
		issued = clientID
	} else if issued == "" || issued == DynamicClientID {
		return nil, false, &AuthError{"registration incomplete: the callback did not contain an issued client ID"}
	}
	token, err := PostForm(AuthBase()+"/api/accounts/oauth/token", []Field{{"grant_type", "authorization_code"},
		{"client_id", issued}, {"code", result["code"]}, {"code_verifier", verifier}, {"redirect_uri", cb.redirectURI()},
		{"resource", Resource}}, 60*time.Second)
	if err != nil {
		var he *HTTPError
		if errors.As(err, &he) {
			code := ErrorCode(decodeReplace(he.Body))
			if code == "" {
				code = "no error code"
			}
			return nil, false, &AuthError{"code exchange failed (HTTP " + strconv.Itoa(he.Code) + ", " + code + "); run `freehand login` again"}
		}
		return nil, false, err
	}
	if !truthy(get(token, "id_token")) {
		return nil, false, &AuthError{"token response did not contain an ID token"}
	}
	claims, err := CheckIDToken(str(get(token, "id_token")), issued, nonce)
	if err != nil {
		return nil, false, err
	}
	sub := str(get(claims, "sub"))
	if reauth && truthy(get(existing, "subject")) && sub != str(get(existing, "subject")) {
		return nil, false, &AuthError{"signed in as a different account; use `freehand login --new-account` to add it"}
	}
	data, err := store.Load()
	if err != nil {
		return nil, false, err
	}
	accounts := get(data, "accounts").(*jsonx.Object)
	acct, _ := get(accounts, sub).(*jsonx.Object)
	if acct == nil || acct.Len() == 0 {
		acct = jsonx.NewObject()
	}
	first := !truthy(get(acct, "client_id"))
	acct.Set("subject", sub)
	acct.Set("email", get(claims, "email"))
	acct.Set("issuer", get(claims, "iss"))
	acct.Set("client_id", issued)
	acct.Set("ext_agent_host_id", hostID)
	if err := applyTokenResponse(acct, token); err != nil {
		return nil, false, err
	}
	if o.Manager {
		acct.Delete("manager_renewal")
	}
	accounts.Set(sub, acct)
	data.Set("active", sub)
	return acct, first, store.Save(data)
}

// Logout revokes the refresh token, then clears the tokens. Keeps the issued client ID and the host ID.
// Returns whether revocation was confirmed.
func Logout(store *Store) (bool, error) {
	data, err := store.Load()
	if err != nil {
		return false, err
	}
	acct := activeOf(data)
	if store.Manager && acct != nil && get(acct, "manager_renewal") == true {
		acct.Delete("manager_renewal")
		if !truthy(get(acct, "refresh_token")) {
			return true, store.Save(data)
		}
	}
	if acct == nil || !truthy(get(acct, "refresh_token")) {
		return true, nil
	}
	revoked := false
	for attempt := 0; attempt < 3; attempt++ {
		cfg, err := GetJSON(AuthBase()+"/.well-known/openid-configuration", "", 60*time.Second)
		var endpoint any
		if err == nil {
			var ok bool
			if endpoint, ok = get(cfg, "revocation_endpoint"), has(cfg, "revocation_endpoint"); !ok {
				err = &ValueError{"KeyError"}
			}
		}
		if err == nil {
			u, parseErr := url.Parse(str(endpoint))
			if parseErr != nil || u.User != nil || u.Scheme+"://"+u.Host != AuthBase() {
				break
			}
			_, err = PostForm(str(endpoint), []Field{{"token", str(get(acct, "refresh_token"))},
				{"token_type_hint", "refresh_token"}, {"client_id", str(get(acct, "client_id"))}}, 60*time.Second)
		}
		if err == nil {
			revoked = true
			break
		}
		var he *HTTPError
		if errors.As(err, &he) {
			if he.Code < 500 {
				break
			}
		}
		Sleep(time.Duration(float64(time.Second) * float64(attempt+1)))
	}
	clearTokens(acct)
	return revoked, store.Save(data)
}

func has(v any, k string) bool {
	if o, ok := v.(*jsonx.Object); ok {
		_, ok := o.Get(k)
		return ok
	}
	return false
}

// Model is one entry of ListModels.
type Model struct{ Slug, Name any }

// ListModels are the models this credential may use, in the server's order.
func ListModels(token, apiBase string, timeout time.Duration) ([]Model, error) {
	if apiBase == "" {
		apiBase = Resource
	}
	for len(apiBase) > 0 && apiBase[len(apiBase)-1] == '/' {
		apiBase = apiBase[:len(apiBase)-1]
	}
	v, err := GetJSON(apiBase+"/models", token, timeout)
	if err != nil {
		return nil, err
	}
	out := []Model{}
	if models, ok := get(v, "models").([]any); ok {
		for _, m := range models {
			vis := "list"
			if has(m, "visibility") {
				if s, ok := get(m, "visibility").(string); ok {
					vis = s
				} else {
					continue
				}
			}
			if vis == "list" && truthy(get(m, "slug")) {
				name := get(m, "display_name")
				if !truthy(name) {
					name = get(m, "slug")
				}
				out = append(out, Model{get(m, "slug"), name})
			}
		}
		return out, nil
	}
	if data, ok := get(v, "data").([]any); ok {
		for _, m := range data {
			if truthy(get(m, "id")) {
				out = append(out, Model{get(m, "id"), get(m, "id")})
			}
		}
	}
	return out, nil
}
