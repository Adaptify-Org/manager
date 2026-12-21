package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

// Vertex AI takes no API key: requests carry an access token from the person's Google sign-in (Application Default
// Credentials: `gcloud auth application-default login`, a service account's file, or the metadata server of a Google
// machine). This reads and refreshes it the way google-auth does for those three kinds.
const (
	GoogleInstall = "Vertex AI needs Google's sign-in library: pip install 'freehand-ai[vertex]'"
	GoogleLogin   = "Not signed in to Google Cloud. Run `gcloud auth application-default login`."
)

// GoogleTokenURL is the endpoint authorized_user credentials refresh at (a variable for tests).
var GoogleTokenURL = "https://oauth2.googleapis.com/token"

// GoogleScopes are the scopes asked for.
var GoogleScopes = []string{"https://www.googleapis.com/auth/cloud-platform"}

const refreshThreshold = 225 * time.Second // google-auth refreshes a token this close to its expiry

type googleCreds struct {
	kind     string // authorized_user, service_account, metadata
	info     Obj
	token    string
	expiry   time.Time
	hasToken bool
}

var (
	googleMu    sync.Mutex
	googleCache *googleCreds
)

// ResetGoogle forgets the cached credentials (for tests).
func ResetGoogle() { googleMu.Lock(); googleCache = nil; googleMu.Unlock() }

func expandUser(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, p[1:])
	}
	return p
}

// GoogleCredentialsFile is where Application Default Credentials are kept on this machine, "" when there are none.
func GoogleCredentialsFile() string {
	if named := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"); named != "" {
		return expandUser(named)
	}
	var root string
	if runtime.GOOS == "windows" {
		appdata := os.Getenv("APPDATA")
		if appdata == "" {
			h, _ := os.UserHomeDir()
			appdata = filepath.Join(h, "AppData", "Roaming")
		}
		root = filepath.Join(appdata, "gcloud")
	} else {
		root = os.Getenv("CLOUDSDK_CONFIG")
		if root == "" {
			h, _ := os.UserHomeDir()
			root = filepath.Join(h, ".config", "gcloud")
		}
	}
	found := filepath.Join(root, "application_default_credentials.json")
	if st, err := os.Stat(found); err == nil && st.Mode().IsRegular() {
		return found
	}
	return ""
}

// googleInstalled is google_installed(): whether Google's sign-in library is there to use. Python asks importlib
// whether `google.auth` (an optional extra, freehand-ai[vertex]) can be imported; the Go port carries the whole
// sign-in (authorized-user refresh, service-account JWT, metadata server), so it is always there.
func googleInstalled() bool { return true }

// GoogleProblem is why there is no Google sign-in to use, in words for the person; "" when there seems to be one.
func GoogleProblem() string {
	if !googleInstalled() {
		return GoogleInstall
	}
	if os.Getenv("GOOGLE_APPLICATION_CREDENTIALS") != "" {
		f := GoogleCredentialsFile()
		if st, err := os.Stat(f); err != nil || !st.Mode().IsRegular() {
			return "GOOGLE_APPLICATION_CREDENTIALS names " + f + ", which does not exist."
		}
	}
	if GoogleCredentialsFile() != "" {
		return ""
	}
	return GoogleLogin
}

func (c *googleCreds) valid() bool {
	return c.hasToken && c.token != "" && time.Now().Add(refreshThreshold).Before(c.expiry)
}

type refreshError struct{ msg string }

func (e *refreshError) Error() string { return e.msg }

type transportError struct{ msg string }

func (e *transportError) Error() string { return e.msg }

func loadGoogle() (*googleCreds, error) {
	file := GoogleCredentialsFile()
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, &NeedLogin{GoogleLogin}
		}
		v, err := jsonx.UnmarshalBytes(raw)
		o, ok := v.(*jsonx.Object)
		if err != nil || !ok {
			return nil, &NeedLogin{GoogleLogin}
		}
		kind, _ := get(o, "type").(string)
		if kind != "authorized_user" && kind != "service_account" {
			return nil, &NeedLogin{GoogleLogin}
		}
		return &googleCreds{kind: kind, info: o}, nil
	}
	if metadataAvailable() {
		return &googleCreds{kind: "metadata"}, nil
	}
	return nil, &NeedLogin{GoogleLogin}
}

func metadataHost() string {
	if h := os.Getenv("GCE_METADATA_HOST"); h != "" {
		return h
	}
	return "metadata.google.internal"
}

func metadataAvailable() bool {
	if os.Getenv("GCE_METADATA_HOST") == "" {
		return false // not probed on an ordinary machine: the lookup would only slow down the error
	}
	_, err := fetchMetadata("/computeMetadata/v1/instance/service-accounts/default/token")
	var he *HTTPError
	return err == nil || errors.As(err, &he)
}

func fetchMetadata(path string) ([]byte, error) {
	req, err := newGet("http://"+metadataHost()+path, map[string]string{"Metadata-Flavor": "Google"})
	if err != nil {
		return nil, err
	}
	return fetch(req, 3*time.Second)
}

func (c *googleCreds) refresh() error {
	var raw Obj
	var err error
	switch c.kind {
	case "authorized_user":
		// google-auth ignores the file's token_uri for authorized_user credentials
		raw, err = PostForm(GoogleTokenURL, []Field{{"grant_type", "refresh_token"}, {"client_id", str(get(c.info, "client_id"))},
			{"client_secret", str(get(c.info, "client_secret"))}, {"refresh_token", str(get(c.info, "refresh_token"))}},
			60*time.Second)
	case "service_account":
		uri := "https://oauth2.googleapis.com/token"
		if u := get(c.info, "token_uri"); truthy(u) {
			uri = str(u)
		}
		var assertion string
		if assertion, err = serviceAccountJWT(c.info, uri); err != nil {
			return &refreshError{err.Error()}
		}
		raw, err = PostForm(uri, []Field{{"grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer"},
			{"assertion", assertion}}, 60*time.Second)
	case "metadata":
		var body []byte
		if body, err = fetchMetadata("/computeMetadata/v1/instance/service-accounts/default/token?scopes=" +
			strings.Join(GoogleScopes, ",")); err == nil {
			var v any
			if v, err = jsonx.UnmarshalBytes(body); err == nil {
				raw, _ = v.(*jsonx.Object)
			}
		}
	}
	if err != nil {
		var he *HTTPError
		if errors.As(err, &he) {
			return &refreshError{"Error code " + strconv.Itoa(he.Code) + ": " + decodeReplace(he.Body)}
		}
		var je *JSONError
		if errors.As(err, &je) {
			return &refreshError{je.Error()}
		}
		return &transportError{err.Error()}
	}
	tok, ok := get(raw, "access_token").(string)
	if !ok || tok == "" {
		return &refreshError{"No access token in response."}
	}
	secs, _ := toFloat(get(raw, "expires_in"))
	c.token, c.hasToken = tok, true
	c.expiry = time.Now().Add(time.Duration(secs * float64(time.Second)))
	return nil
}

func serviceAccountJWT(info Obj, aud string) (string, error) {
	block, _ := pem.Decode([]byte(str(get(info, "private_key"))))
	if block == nil {
		return "", errors.New("could not parse the service account private key")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		var ok bool
		if key, ok = k.(*rsa.PrivateKey); !ok {
			return "", errors.New("the service account key is not an RSA key")
		}
	} else if key, err = x509.ParsePKCS1PrivateKey(block.Bytes); err != nil {
		return "", err
	}
	now := time.Now().Unix()
	header := jsonx.Obj("alg", "RS256", "typ", "JWT")
	if kid := get(info, "private_key_id"); truthy(kid) {
		header.Set("kid", kid)
	}
	claims := jsonx.Obj("iss", get(info, "client_email"), "scope", strings.Join(GoogleScopes, " "), "aud", aud,
		"iat", now, "exp", now+3600)
	h, _ := jsonx.Marshal(header, jsonx.Compact)
	c, _ := jsonx.Marshal(claims, jsonx.Compact)
	signing := B64URL([]byte(h)) + "." + B64URL([]byte(c))
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + B64URL(sig), nil
}

// GoogleToken is an access token from the Google sign-in, refreshed when it is about to expire or when forced (the
// service refused the last one). NeedLogin when there is none to use; AuthError when Google could not be reached.
func GoogleToken(forceRefresh bool) (string, error) {
	if !googleInstalled() {
		return "", &NeedLogin{GoogleInstall}
	}
	googleMu.Lock()
	defer googleMu.Unlock()
	creds := googleCache
	if creds == nil {
		var err error
		if creds, err = loadGoogle(); err != nil {
			return "", err
		}
		googleCache = creds
	}
	if forceRefresh || !creds.valid() {
		if err := creds.refresh(); err != nil {
			var re *refreshError
			if errors.As(err, &re) {
				googleCache = nil // a revoked or expired sign-in: read it again once the person renews it
				return "", &NeedLogin{"The Google sign-in could not be refreshed (" + re.msg + "). Run `gcloud auth application-default login`."}
			}
			return "", &AuthError{"Google's sign-in service could not be reached: " + err.Error()}
		}
	}
	return creds.token, nil
}
