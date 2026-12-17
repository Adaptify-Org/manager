package auth

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/golden"
	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

const (
	hookNow  = 1700000000.25
	hookSave = "2023-11-14T22:13:20Z"
	farExp   = 4102444800
)

var hookSleeps []float64

// installHooks fixes time, secrets and uuid the way parity/gen_auth.py does.
func installHooks(t *testing.T) {
	Now = func() float64 { return hookNow }
	SaveTime = func() string { return hookSave }
	Sleep = func(d time.Duration) { hookSleeps = append(hookSleeps, d.Seconds()) }
	calls := 0
	TokenBytes = func(n int) []byte {
		b := make([]byte, n)
		base := 0
		if calls > 0 {
			base = 100 + 50*(calls-1)
		}
		for i := range b {
			if calls == 0 {
				b[i] = byte(i)
			} else {
				b[i] = byte(base + i)
			}
		}
		calls++
		return b
	}
	NewUUID = func() string { return "00000000-0000-4000-8000-000000000001" }
	hookSleeps = nil
	t.Cleanup(func() {
		Now = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }
		SaveTime = func() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }
		Sleep = time.Sleep
	})
}

func canon(v any) string {
	s, err := jsonx.Marshal(v, jsonx.NoASCIISorted)
	if err != nil {
		return fmt.Sprintf("<unencodable %T: %v>", v, err)
	}
	return s
}

func list(v any) []any { l, _ := v.([]any); return l }

func TestGolden(t *testing.T) {
	cases := golden.Load(t, "auth")
	if len(cases) < 100 {
		t.Fatalf("only %d vectors", len(cases))
	}
	for _, c := range cases {
		c := c
		t.Run(c.Fn+"/"+c.Name, func(t *testing.T) {
			installHooks(t)
			t.Setenv("FREEHAND_AUTH_BASE", "")
			a := c.Args
			var got any
			switch c.Fn {
			case "b64url":
				var b []byte
				h := a[0].(string)
				for i := 0; i+1 < len(h); i += 2 {
					n, _ := strconv.ParseUint(h[i:i+2], 16, 8)
					b = append(b, byte(n))
				}
				got = B64URL(b)
			case "pkce_challenge":
				got = B64URL(sha256sum(a[0].(string)))
			case "urlencode":
				var fs []Field
				for _, f := range list(a[0]) {
					fs = append(fs, Field{list(f)[0].(string), list(f)[1].(string)})
				}
				got = Encode(fs)
			case "jwt_claims":
				v, err := JWTClaims(a[0].(string))
				got = errOr(v, err)
			case "error_code":
				got = ErrorCode(a[0].(string))
				if got == "" && c.Want == nil {
					got = nil
				}
			case "check_id_token":
				v, err := CheckIDToken(a[0].(string), a[1].(string), a[2].(string))
				got = errOr(v, err)
			case "apply_token_response":
				acct := jsonx.MustUnmarshal(canonOrdered(a[0])).(Obj)
				err := applyTokenResponse(acct, a[1].(Obj))
				got = errOr(acct, err)
			case "scenario":
				got = runScenario(t, a[0].(Obj))
			default:
				t.Fatalf("unknown fn %s", c.Fn)
			}
			if g, w := canon(got), canon(c.Want); g != w {
				t.Fatalf("mismatch\n got: %s\nwant: %s", g, w)
			}
		})
	}
}

func canonOrdered(v any) string { return jsonx.MustMarshal(v, jsonx.NoASCII) }

func errOr(v any, err error) any {
	if err != nil {
		return jsonx.Obj("error", true)
	}
	return v
}

func errShape(err error, msg bool) Obj {
	name := "Exception"
	switch err.(type) {
	case *NeedLogin:
		name = "NeedLogin"
	case *AuthError:
		name = "AuthError"
	case *HTTPError:
		name = "HTTPError"
	case *URLError:
		name = "URLError"
	case *ValueError, *JSONError:
		name = "ValueError"
	}
	o := jsonx.Obj("type", name)
	if msg {
		o.Set("msg", err.Error())
	}
	return o
}

type fakeServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	counts   map[string]int
	requests []any
	routes   Obj
	dynamic  map[string]func(form url.Values) (int, string)
}

func newFakeServer(routes Obj) *fakeServer {
	f := &fakeServer{counts: map[string]int{}, routes: routes, dynamic: map[string]func(url.Values) (int, string){}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		h := jsonx.NewObject()
		for _, k := range []string{"accept", "authorization", "content-type"} {
			if v := r.Header.Get(k); v != "" {
				h.Set(k, v)
			}
		}
		f.requests = append(f.requests, jsonx.Obj("method", r.Method, "path", r.URL.RequestURI(),
			"body", strings.ReplaceAll(string(raw), f.srv.URL, "{BASE}"), "headers", h))
		status, body := 404, "{}"
		if dyn := f.dynamic[r.URL.Path]; dyn != nil {
			form, _ := url.ParseQuery(string(raw))
			status, body = dyn(form)
		} else if l, ok := f.routes.Get(r.URL.Path); ok {
			resp := list(l)
			k := f.counts[r.URL.Path]
			f.counts[r.URL.Path] = k + 1
			if k >= len(resp) {
				k = len(resp) - 1
			}
			pair := list(resp[k])
			status, body = int(pair[0].(int64)), pair[1].(string)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, strings.ReplaceAll(body, "{BASE}", f.srv.URL))
	}))
	return f
}

func jwtOf(claims Obj) string {
	h := B64URL([]byte(`{"alg": "none"}`))
	c := B64URL([]byte(jsonx.MustMarshal(claims, jsonx.Default)))
	return h + "." + c + ".sig"
}

func runScenario(t *testing.T, sc Obj) any {
	g := func(k string) any { v, _ := sc.Get(k); return v }
	routes, _ := g("routes").(Obj)
	if routes == nil {
		routes = jsonx.NewObject()
	}
	srv := newFakeServer(routes)
	defer srv.srv.Close()
	home := filepath.Join(t.TempDir(), "home")
	os.MkdirAll(home, 0o755)
	for _, k := range []string{"FREEHAND_HOME", "FREEHAND_AUTH_BASE", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUDSDK_CONFIG"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("FREEHAND_HOME", home)
	base := srv.srv.URL
	if v, _ := g("base_slash").(bool); v {
		base += "/"
	}
	t.Setenv("FREEHAND_AUTH_BASE", base)
	if env, ok := g("env").(Obj); ok {
		env.Each(func(k string, v any) bool {
			t.Setenv(k, strings.ReplaceAll(v.(string), "{HOME}", home))
			return true
		})
	}
	if files, ok := g("files").(Obj); ok {
		files.Each(func(name string, v any) bool {
			p := filepath.Join(home, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			text := strings.ReplaceAll(strings.ReplaceAll(v.(string), "{BASE}", srv.srv.URL), "{HOME}", home)
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			return true
		})
	}
	ResetGoogle()
	privateHomes.Delete(home)
	hookSleeps = nil
	store := NewStore("")
	port := ""
	norm := func(s string) string {
		s = normJWT(s, srv.srv.URL)
		s = strings.ReplaceAll(s, url.QueryEscape(srv.srv.URL), "{BASE}")
		s = strings.ReplaceAll(s, srv.srv.URL, "{BASE}")
		if port != "" {
			s = strings.ReplaceAll(s, "127.0.0.1%3A"+port, "127.0.0.1%3A{PORT}")
			s = strings.ReplaceAll(s, "127.0.0.1:"+port, "127.0.0.1:{PORT}")
		}
		return strings.ReplaceAll(s, home, "{HOME}")
	}
	var normVal func(v any) any
	normVal = func(v any) any {
		switch x := v.(type) {
		case string:
			return norm(x)
		case []any:
			out := make([]any, len(x))
			for i := range x {
				out[i] = normVal(x[i])
			}
			return out
		case Obj:
			o := jsonx.NewObject()
			x.Each(func(k string, e any) bool { o.Set(k, normVal(e)); return true })
			return o
		}
		return v
	}
	var results []any
	for _, opv := range list(g("ops")) {
		op := list(opv)
		kind := op[0].(string)
		var r any
		var err error
		switch kind {
		case "api_keys":
			r = store.APIKeys()
		case "set_api_key":
			var val *string
			if s, ok := op[2].(string); ok {
				val = &s
			}
			r, err = store.SetAPIKey(op[1].(string), val)
		case "has_login":
			r, err = store.HasLogin()
		case "active":
			var a Obj
			if a, err = store.Active(); a != nil {
				r = a
			}
		case "host_id":
			r, err = store.HostID()
		case "access_token":
			r, err = store.AccessToken(op[1].(bool), 60*time.Second)
		case "logout":
			r, err = Logout(store)
		case "list_models":
			var ms []Model
			ms, err = ListModels(op[1].(string), srv.srv.URL+op[2].(string), 5*time.Second)
			out := []any{}
			for _, m := range ms {
				out = append(out, jsonx.Obj("slug", m.Slug, "name", m.Name))
			}
			r = out
			if err == nil {
				// the generator records Python's list of {"slug","name"} dicts
				r = out
			}
		case "google_token":
			r, err = GoogleToken(op[1].(bool))
		case "google_problem":
			if p := GoogleProblem(); p != "" {
				r = p
			}
		case "google_file":
			if p := GoogleCredentialsFile(); p != "" {
				r = p
			}
		case "login":
			r, err = doLogin(srv, op[1].(Obj), &port)
		default:
			t.Fatalf("unknown op %s", kind)
		}
		if err != nil {
			results = append(results, jsonx.Obj("error", errShape(err, kind != "google_token")))
			continue
		}
		results = append(results, jsonx.Obj("ok", r))
	}
	for i, r := range results {
		results[i] = normVal(r)
		if o := results[i].(Obj); o != nil {
			if e, ok := o.Get("error"); ok {
				e.(Obj).Each(func(k string, v any) bool {
					if k == "msg" {
						e.(Obj).Set(k, norm(v.(string)))
					}
					return true
				})
			}
		}
	}
	files := jsonx.NewObject()
	var names []string
	filepath.Walk(home, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			rel, _ := filepath.Rel(home, p)
			names = append(names, rel)
		}
		return nil
	})
	sort.Strings(names)
	for _, n := range names {
		raw, _ := os.ReadFile(filepath.Join(home, n))
		files.Set(n, norm(string(raw)))
	}
	formReq, _ := g("form_requests").(bool)
	reqs := []any{}
	for _, r := range srv.requests {
		o := r.(Obj)
		body, _ := o.Get("body")
		bs := norm(body.(string))
		var out any = bs
		hdrs, _ := o.Get("headers")
		if formReq {
			hdrs = jsonx.NewObject()
			if bs != "" {
				q, _ := url.ParseQuery(bs)
				var ks []string
				for k := range q {
					ks = append(ks, k)
				}
				sort.Strings(ks)
				po := jsonx.NewObject()
				for _, k := range ks {
					po.Set(k, q.Get(k))
				}
				out = po
			}
		}
		m, _ := o.Get("method")
		p, _ := o.Get("path")
		reqs = append(reqs, jsonx.Obj("method", m, "path", p, "body", out, "headers", hdrs))
	}
	sl := []any{}
	for _, s := range hookSleeps {
		sl = append(sl, s)
	}
	return jsonx.Obj("results", results, "files", files, "requests", reqs, "sleeps", sl)
}

// doLogin runs Login with a scripted browser, like gen_auth.login.
func doLogin(srv *fakeServer, opts Obj, port *string) (any, error) {
	og := func(k string) any { v, _ := opts.Get(k); return v }
	callbacks := list(og("callbacks"))
	if len(callbacks) == 0 {
		callbacks = []any{jsonx.Obj("code", "CODE", "client_id", "client-issued-1")}
	}
	var query Obj
	var mu sync.Mutex
	notes := []any{}
	srv.mu.Lock()
	srv.dynamic["/api/accounts/oauth/token"] = func(form url.Values) (int, string) {
		if st, ok := og("token_status").(int64); ok && st != 200 {
			body, _ := og("token_body").(string)
			if body == "" {
				body = "{}"
			}
			return int(st), body
		}
		pick := func(k string, def any) any {
			if v, ok := opts.Get(k); ok {
				return v
			}
			return def
		}
		mu.Lock()
		nonce, _ := query.Get("nonce")
		mu.Unlock()
		claims := jsonx.Obj("iss", pick("iss", srv.srv.URL), "aud", pick("aud", form.Get("client_id")),
			"nonce", pick("nonce", nonce), "exp", pick("exp", int64(farExp)), "sub", pick("sub", "user-1"),
			"email", pick("email", "a@example.com"))
		resp := jsonx.Obj("access_token", "AT-1", "refresh_token", "RT-1", "expires_in", int64(3600), "token_type", "Bearer",
			"scope", pick("scope", Scope))
		if v, _ := og("no_id_token").(bool); !v {
			resp.Set("id_token", jwtOf(claims))
		}
		return 200, jsonx.MustMarshal(resp, jsonx.Default)
	}
	srv.mu.Unlock()
	o := DefaultOptions()
	o.Port = 0
	o.NewAccount, _ = og("new_account").(bool)
	o.Timeout = 20 * time.Second
	o.Notify = func(m string) { notes = append(notes, m) }
	o.OpenBrowser = func(u string) {
		pu, _ := url.Parse(u)
		q := jsonx.NewObject()
		for _, kv := range strings.Split(pu.RawQuery, "&") {
			k, v, _ := strings.Cut(kv, "=")
			ku, _ := url.QueryUnescape(k)
			vu, _ := url.QueryUnescape(v)
			if _, ok := q.Get(ku); !ok {
				q.Set(ku, vu)
			}
		}
		mu.Lock()
		query = q
		mu.Unlock()
		redirect, _ := q.Get("redirect_uri")
		ru, _ := url.Parse(redirect.(string))
		*port = ru.Port()
		state, _ := q.Get("state")
		go func() {
			for _, cbv := range callbacks {
				cb := cbv.(Obj)
				params := url.Values{}
				good := true
				cb.Each(func(k string, v any) bool {
					if k == "good_state" {
						good = v.(bool)
					} else {
						params.Set(k, v.(string))
					}
					return true
				})
				if good {
					params.Set("state", state.(string))
				} else {
					params.Set("state", "wrong")
				}
				if resp, err := http.Get(redirect.(string) + "?" + params.Encode()); err == nil {
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
				}
			}
		}()
	}
	acct, first, err := Login(NewStore(""), o)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	return jsonx.Obj("acct", acct, "first", first, "notes", notes, "authorize", query), nil
}

var jwtRe = regexp.MustCompile(`[A-Za-z0-9_-]+\.([A-Za-z0-9_-]+)\.sig`)

// normJWT puts {BASE} in place of the server address inside the test ID tokens' payloads (see gen_auth._jwt_norm).
func normJWT(s, base string) string {
	return jwtRe.ReplaceAllStringFunc(s, func(m string) string {
		payload := jwtRe.FindStringSubmatch(m)[1]
		raw, err := base64.RawURLEncoding.DecodeString(payload)
		if err != nil {
			return m
		}
		fixed := B64URL([]byte(strings.ReplaceAll(string(raw), base, "{BASE}")))
		return strings.Replace(m, payload, fixed, 1)
	})
}
