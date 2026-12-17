package common

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
)

func envLower(name string) string {
	if v := os.Getenv(strings.ToLower(name)); v != "" {
		return v
	}
	return os.Getenv(strings.ToUpper(name))
}

// ProxyFromEnv is urllib.request.getproxies_environment + proxy_bypass_environment: the lower-case variable wins,
// no_proxy entries match as host suffixes, and unlike net/http a loopback address is not exempt.
func ProxyFromEnv(req *http.Request) (*url.URL, error) {
	raw := envLower(req.URL.Scheme + "_proxy")
	if raw == "" {
		return nil, nil
	}
	if noProxy := envLower("no_proxy"); noProxy != "" {
		if noProxy == "*" {
			return nil, nil
		}
		host := req.URL.Host
		hostonly := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			hostonly = h
		}
		for _, name := range strings.Split(noProxy, ",") {
			name = strings.TrimLeft(strings.TrimSpace(name), ".")
			if name == "" {
				continue
			}
			re := regexp.MustCompile(`(?i)^(.+\.)?` + regexp.QuoteMeta(name) + `$`)
			if re.MatchString(hostonly) || re.MatchString(host) {
				return nil, nil
			}
		}
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	return url.Parse(raw)
}
