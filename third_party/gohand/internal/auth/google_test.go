package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

func googleEnv(t *testing.T, creds string) {
	dir := t.TempDir()
	p := filepath.Join(dir, "adc.json")
	os.WriteFile(p, []byte(creds), 0o600)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", p)
	ResetGoogle()
	t.Cleanup(ResetGoogle)
}

func TestGoogleAuthorizedUserRefresh(t *testing.T) {
	var n atomic.Int32
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(raw))
		k := n.Add(1)
		fmt.Fprintf(w, `{"access_token": "ya29.%d", "expires_in": 3600}`, k)
	}))
	defer srv.Close()
	old := GoogleTokenURL
	GoogleTokenURL = srv.URL
	defer func() { GoogleTokenURL = old }()
	googleEnv(t, `{"type": "authorized_user", "client_id": "gc", "client_secret": "gs", "refresh_token": "gr"}`)
	for i, want := range []struct {
		force bool
		tok   string
	}{{false, "ya29.1"}, {false, "ya29.1"}, {true, "ya29.2"}} {
		got, err := GoogleToken(want.force)
		if err != nil || got != want.tok {
			t.Fatalf("call %d: %q %v", i, got, err)
		}
	}
	if form.Get("grant_type") != "refresh_token" || form.Get("client_id") != "gc" || form.Get("refresh_token") != "gr" {
		t.Fatalf("form %v", form)
	}
}

func TestGoogleRefreshDeniedThenRecovers(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(400)
			io.WriteString(w, `{"error": "invalid_grant"}`)
			return
		}
		io.WriteString(w, `{"access_token": "ya29.ok", "expires_in": 10}`)
	}))
	defer srv.Close()
	old := GoogleTokenURL
	GoogleTokenURL = srv.URL
	defer func() { GoogleTokenURL = old }()
	googleEnv(t, `{"type": "authorized_user", "client_id": "gc", "client_secret": "gs", "refresh_token": "gr"}`)
	_, err := GoogleToken(false)
	var nl *NeedLogin
	if !errors.As(err, &nl) || !strings.Contains(nl.Msg, "gcloud auth application-default login") {
		t.Fatalf("got %v", err)
	}
	// a token that lasts less than google-auth's refresh margin is refreshed on every call
	for i := 0; i < 2; i++ {
		if tok, err := GoogleToken(false); err != nil || tok != "ya29.ok" {
			t.Fatalf("%q %v", tok, err)
		}
	}
	if n.Load() != 3 {
		t.Fatalf("%d requests", n.Load())
	}
}

func TestGoogleUnreachableIsRetryable(t *testing.T) {
	old := GoogleTokenURL
	GoogleTokenURL = "http://127.0.0.1:1/token"
	defer func() { GoogleTokenURL = old }()
	googleEnv(t, `{"type": "authorized_user", "client_id": "a", "client_secret": "b", "refresh_token": "c"}`)
	_, err := GoogleToken(false)
	var ae *AuthError
	if !errors.As(err, &ae) || !strings.HasPrefix(ae.Msg, "Google's sign-in service could not be reached") {
		t.Fatalf("got %v", err)
	}
}

func TestGoogleServiceAccountJWT(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	var assertion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f, _ := url.ParseQuery(string(raw))
		if f.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Errorf("grant %q", f.Get("grant_type"))
		}
		assertion = f.Get("assertion")
		io.WriteString(w, `{"access_token": "ya29.sa", "expires_in": 3600}`)
	}))
	defer srv.Close()
	info := jsonx.Obj("type", "service_account", "client_email", "sa@p.iam", "private_key", pemKey, "private_key_id", "kid1",
		"token_uri", srv.URL)
	googleEnv(t, jsonx.MustMarshal(info, jsonx.Default))
	tok, err := GoogleToken(false)
	if err != nil || tok != "ya29.sa" {
		t.Fatalf("%q %v", tok, err)
	}
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		t.Fatalf("assertion %q", assertion)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatal(err)
	}
	cl := mustClaims(t, assertion)
	if get(cl, "iss") != "sa@p.iam" || get(cl, "aud") != srv.URL || get(cl, "scope") != GoogleScopes[0] {
		t.Fatalf("claims %v", jsonx.MustMarshal(cl, jsonx.Default))
	}
}

func mustClaims(t *testing.T, tok string) Obj {
	c, err := JWTClaims(tok)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStoreFilesArePrivate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "h")
	s := NewStore(root)
	v := "k"
	if _, err := s.SetAPIKey("A", &v); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(s.Path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("auth.json mode %v %v", st, err)
	}
	if st, _ := os.Stat(root); st.Mode().Perm() != 0o700 {
		t.Fatalf("home mode %v", st.Mode())
	}
}

func TestConcurrentRefreshIsSerialized(t *testing.T) {
	// two stores (two "processes") refresh at once: the second must reuse the first one's rotated token
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		fmt.Fprintf(w, `{"access_token": "AT-%d", "refresh_token": "RT-%d", "expires_in": 3600, "scope": "%s"}`, n.Add(1), n.Load(), PlanScope)
	}))
	defer srv.Close()
	root := t.TempDir()
	t.Setenv("FREEHAND_AUTH_BASE", srv.URL)
	acct := jsonx.Obj("client_id", "c", "access_token", "old", "refresh_token", "RT-0", "expires_at", float64(1), "plan_usage", true)
	data := jsonx.Obj("active", "u", "accounts", jsonx.Obj("u", acct))
	if err := NewStore(root).Save(data); err != nil {
		t.Fatal(err)
	}
	res := make(chan string, 2)
	for i := 0; i < 2; i++ {
		go func() {
			tok, err := NewStore(root).AccessToken(false, 5*time.Second)
			if err != nil {
				tok = err.Error()
			}
			res <- tok
		}()
	}
	a, b := <-res, <-res
	if a != "AT-1" || b != "AT-1" || n.Load() != 1 {
		t.Fatalf("%q %q after %d refreshes", a, b, n.Load())
	}
}
