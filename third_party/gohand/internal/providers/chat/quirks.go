package chat

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"unicode"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
)

var interleavedHosts = []string{"deepseek.com", "moonshot.ai", "moonshot.cn", "kimi.ai", "kimi.com", "bigmodel.cn", "z.ai",
	"minimax.io", "minimax.cn", "minimaxi.com", "aliyuncs.com", "qwencloud.com"}
var fillHosts = []string{"deepseek.com", "moonshot.ai", "moonshot.cn", "kimi.ai", "kimi.com", "bigmodel.cn", "z.ai"}
var interleavedRE = regexp.MustCompile(`(?i)^(?:deepseek-(?:reasoner|r[0-9]|v3\.2|v[4-9]|flash)|kimi-k[2-9]|glm-(?:4\.[5-9]|[5-9])|minimax-m[2-9]|qwen[3-9]|qwq)`)
var fillRE = regexp.MustCompile(`^(?:deepseek-(?:reasoner|r[0-9]|v[4-9])|kimi-k[2-9]|glm-)`)
var glmAlwaysRE = regexp.MustCompile(`^glm-(?:5\.[3-9]|[6-9])`)
var mistralModels = []string{"mistral", "codestral", "devstral", "ministral", "pixtral"}

func hasAnyPrefix(s string, ps ...string) bool {
	for _, p := range ps {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func hasAnySuffix(s string, ps ...string) bool {
	for _, p := range ps {
		if strings.HasSuffix(s, p) {
			return true
		}
	}
	return false
}

// Hostname is urllib.parse.urlparse(url).hostname lowercased, or "" when there is none. An error is Python's
// ValueError for an unbalanced or non-IPv6 bracketed host.
func Hostname(raw string) (string, error) {
	u := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, strings.TrimLeftFunc(raw, func(r rune) bool { return r <= ' ' }))
	rest := u
	if i := strings.IndexByte(u, ':'); i > 0 {
		ok := unicode.IsLetter(rune(u[0])) && u[0] < 0x80
		for _, c := range u[:i] {
			if !(c < 0x80 && (unicode.IsLetter(c) || unicode.IsDigit(c) || c == '+' || c == '-' || c == '.')) {
				ok = false
			}
		}
		if ok {
			rest = u[i+1:]
		}
	}
	if !strings.HasPrefix(rest, "//") {
		return "", nil
	}
	netloc := rest[2:]
	if i := strings.IndexAny(netloc, "/?#"); i >= 0 {
		netloc = netloc[:i]
	}
	if i := strings.LastIndexByte(netloc, '@'); i >= 0 {
		netloc = netloc[i+1:]
	}
	if (strings.Contains(netloc, "[") && !strings.Contains(netloc, "]")) || (strings.Contains(netloc, "]") && !strings.Contains(netloc, "[")) {
		return "", errors.New("ValueError: Invalid IPv6 URL")
	}
	if i, j := strings.IndexByte(netloc, '['), strings.IndexByte(netloc, ']'); i >= 0 && j > i {
		inner := netloc[i+1 : j]
		if !(len(inner) > 1 && (inner[0] == 'v' || inner[0] == 'V')) {
			if a, err := netip.ParseAddr(inner); err != nil || !a.Is6() {
				return "", errors.New("ValueError: bracketed host is not a valid IPv6 address")
			}
		}
	}
	var host string
	if strings.HasPrefix(netloc, "[") {
		i := strings.IndexByte(netloc, ']')
		if i < 0 {
			host = netloc[1:]
			if j := strings.IndexByte(host, ':'); j >= 0 {
				host = host[:j]
			}
		} else {
			host = netloc[1:i]
		}
	} else {
		host = netloc
		if j := strings.IndexByte(host, ':'); j >= 0 {
			host = host[:j]
		}
	}
	return strings.ToLower(host), nil
}

// Target is _chat_target: (host, lowercased model, model slug).
func Target(apiBase, model any) (host, raw, slug string, err error) {
	host, err = Hostname(strOr(apiBase))
	if err != nil {
		return
	}
	raw = strings.ToLower(strOr(model))
	slug = raw
	if i := strings.LastIndexByte(slug, '/'); i >= 0 {
		slug = slug[i+1:]
	}
	if i := strings.IndexByte(slug, '@'); i >= 0 {
		slug = slug[:i]
	}
	return
}

// settingIn is `setting in (True, "a", ...)` / `(False, ...)`: True == 1 == 1.0, False == 0 == 0.0 in Python.
func settingIn(setting any, b bool, words ...string) bool {
	switch x := setting.(type) {
	case bool:
		return x == b
	case int64:
		return (x == 1) == b && (x == 0 || x == 1)
	case float64:
		return (x == 1) == b && (x == 0 || x == 1)
	case string:
		for _, w := range words {
			if x == w {
				return true
			}
		}
	}
	return false
}

// SendsReasoning is _chat_sends_reasoning: (send_reasoning, fill_empty_on_tool_calls).
func SendsReasoning(setting any, host, slug string, items []any) (bool, bool) {
	interleaved := hasAnySuffixes(host, interleavedHosts) || interleavedRE.MatchString(slug)
	if !interleaved {
		for _, i := range items {
			if io, ok := i.(*Object); ok && truthy(getAny(io, "reasoning_details")) {
				interleaved = true
				break
			}
		}
	}
	fill := hasAnySuffixes(host, fillHosts) || fillRE.MatchString(slug)
	if settingIn(setting, true, "on", "true", "always") {
		return true, fill
	}
	if settingIn(setting, false, "off", "false", "never") {
		return false, false
	}
	return interleaved || strings.Contains(host, "openrouter.ai"), fill
}

func hasAnySuffixes(s string, suffixes []string) bool { return hasAnySuffix(s, suffixes...) }

// Effort is _chat_effort: the provider's own field names for a reasoning effort. request_extra overrides these.
func Effort(effort any, host, slug string) *Object {
	out := jsonx.NewObject()
	if !truthy(effort) {
		return out
	}
	eff := pyStr(effort)
	off := eff == "none" || eff == "off"
	val := func(s string) any {
		if off {
			return "none"
		}
		return s
	}
	thinking := func(t string) *Object { return obj("type", t) }
	switch {
	case strings.Contains(host, "openrouter.ai"):
		return obj("reasoning", obj("effort", val(eff)))
	case strings.HasSuffix(host, ".mistral.ai") && strings.HasPrefix(slug, "deepseek-v4"):
		return obj("reasoning_effort", val(eff))
	case strings.HasSuffix(host, "deepseek.com") || hasAnyPrefix(slug, "deepseek-reasoner", "deepseek-v3.2", "deepseek-v4"):
		if off {
			return obj("thinking", thinking("disabled"))
		}
		o := obj("thinking", thinking("enabled"))
		if hasAnyPrefix(slug, "deepseek-v4", "deepseek-flash") {
			o.Set("reasoning_effort", eff)
		}
		return o
	case hasAnySuffix(host, "moonshot.ai", "moonshot.cn", "kimi.ai", "kimi.com") || hasAnyPrefix(slug, "kimi-k2", "kimi-k3"):
		if strings.HasPrefix(slug, "kimi-k3") {
			if off {
				return out
			}
			return obj("reasoning_effort", eff)
		}
		if strings.HasPrefix(slug, "kimi-k2.7") {
			return obj("thinking", thinking("enabled"))
		}
		if hasAnyPrefix(slug, "kimi-k2.5", "kimi-k2.6") {
			if off {
				return obj("thinking", thinking("disabled"))
			}
			return obj("thinking", thinking("enabled"))
		}
		return out
	case hasAnySuffix(host, "bigmodel.cn", "z.ai") || hasAnyPrefix(slug, "glm-4.5", "glm-4.6", "glm-4.7", "glm-5"):
		if glmAlwaysRE.MatchString(slug) { // GLM-5.3 and later always think; disabled -> error
			if off {
				return obj("thinking", thinking("enabled"))
			}
			return obj("thinking", thinking("enabled"), "reasoning_effort", eff)
		}
		if strings.HasPrefix(slug, "glm-5.2") && !off {
			return obj("thinking", thinking("enabled"), "reasoning_effort", eff)
		}
		if off {
			return obj("thinking", thinking("disabled"))
		}
		return obj("thinking", thinking("enabled"))
	case slug == "minimax-m4" && (host == "api.minimax.io" || host == "api.minimax.cn" || host == "api.minimaxi.com"):
		switch eff {
		case "low", "medium", "high", "xhigh", "max":
			return obj("reasoning_effort", eff)
		}
		return out
	case hasAnySuffix(host, "minimax.io", "minimax.cn", "minimaxi.com") || hasAnyPrefix(slug, "minimax-m2", "minimax-m3"):
		if strings.HasPrefix(slug, "minimax-m3.1") {
			if off {
				return out
			}
			return obj("reasoning_effort", eff)
		}
		if strings.HasPrefix(slug, "minimax-m3") {
			if off {
				return obj("thinking", thinking("disabled"))
			}
			return obj("thinking", thinking("adaptive"))
		}
		return out
	case hasAnySuffix(host, "aliyuncs.com", "qwencloud.com"):
		if off {
			return obj("enable_thinking", false)
		}
		o := obj("enable_thinking", true)
		if hasAnyPrefix(slug, "qwen3.8", "qwen4") {
			o.Set("reasoning_effort", eff)
		}
		return o
	case strings.HasSuffix(host, "mistral.ai") || hasAnyPrefix(slug, "mistral-large-4", "mistral-medium-26", "mistral-medium-3"):
		if strings.HasPrefix(slug, "mistral-large-4") {
			if off {
				return out
			}
			return obj("reasoning_effort", eff)
		}
		if hasAnyPrefix(slug, "mistral-medium-26", "mistral-medium-3") {
			return obj("reasoning_effort", val(eff))
		}
		return out
	case strings.HasSuffix(host, "groq.com") && hasAnyPrefix(slug, "gpt-oss", "qwen3"):
		if off {
			if strings.HasPrefix(slug, "qwen3") {
				return obj("reasoning_effort", "none")
			}
			return out
		}
		return obj("reasoning_effort", eff)
	case strings.Contains(host, "generativelanguage.googleapis.com") || hasAnyPrefix(slug, "gemini-2.5", "gemini-3", "gemini-4",
		"o1", "o3", "o4", "gpt-5", "gpt-6", "grok-3-mini", "grok-4", "qwen3", "qwen4"):
		if off && strings.Contains(host, "generativelanguage.googleapis.com") {
			return out
		}
		return obj("reasoning_effort", eff)
	}
	return out
}

// MistralID is _mistral_id: Mistral wants 9-character alphanumeric tool-call IDs. mapping is shared per request.
func MistralID(raw any, mapping map[string]string) string {
	s := strOr(raw)
	if v, ok := mapping[s]; ok {
		return v
	}
	var clean []rune
	for _, ch := range s {
		if unicode.IsLetter(ch) || unicode.IsNumber(ch) {
			clean = append(clean, ch)
		}
	}
	digest := sha256hex(s)
	var cand string
	if len(clean) >= 9 {
		cand = string(clean[:9])
	} else {
		cand = runeSlice(string(clean)+digest, 0, 9)
	}
	if cand == "" {
		cand = "call00001"
	}
	used := map[string]bool{}
	for _, v := range mapping {
		used[v] = true
	}
	for used[cand] {
		cand = sha256hex(cand + "x")[:9]
	}
	mapping[s] = cand
	return cand
}

// MergeStreamList is _merge_stream_list: accumulate streamed indexed dicts (OpenRouter reasoning_details).
func MergeStreamList(acc []any, incoming any) []any {
	list, ok := incoming.([]any)
	if !ok {
		return acc
	}
	for _, it := range list {
		item, ok := it.(*Object)
		if !ok {
			continue
		}
		idx, isInt := item.Get("index")
		n, okInt := idx.(int64)
		if isInt && okInt && n >= 0 && int(n) < len(acc) {
			cur := acc[n].(*Object)
			if pyEqual(getAny(cur, "type"), getAny(item, "type")) {
				item.Each(func(k string, v any) bool {
					s, isStr := v.(string)
					if (k == "text" || k == "summary" || k == "data" || k == "signature") && isStr {
						cur.Set(k, strOr(getAny(cur, k))+s)
					} else if v != nil {
						cur.Set(k, v)
					}
					return true
				})
				continue
			}
		}
		acc = append(acc, copyObj(item))
	}
	return acc
}

// MarkAnthropicCache is _chat_mark_anthropic_cache: OpenRouter forwards cache_control on anthropic/* models.
func MarkAnthropicCache(messages []any) []any {
	out := make([]any, len(messages))
	for i, m := range messages {
		out[i] = copyObj(m.(*Object))
	}
	targets := []int{0}
	if len(out) > 1 {
		targets = append(targets, len(out)-1)
	}
	for _, idx := range targets {
		m := out[idx].(*Object)
		c := getAny(m, "content")
		cc := func() *Object { return obj("type", "ephemeral") }
		if s, ok := c.(string); ok && s != "" {
			out[idx] = merged(m, "content", []any{obj("type", "text", "text", s, "cache_control", cc())})
		} else if l, ok := c.([]any); ok && len(l) > 0 {
			if last, ok := l[len(l)-1].(*Object); ok && !hasKey(last, "cache_control") {
				blocks := append([]any(nil), l...)
				blocks[len(blocks)-1] = merged(last, "cache_control", cc())
				out[idx] = merged(m, "content", blocks)
			}
		}
	}
	return out
}

// Deployment is providers.deployment: the model name a request carries (gateway "accounts" prefixes).
func Deployment(model any, accounts any) string {
	name := strOr(model)
	acc, ok := accounts.(*Object)
	if !ok {
		return name
	}
	res := name
	found := false
	acc.Each(func(prefix string, account any) bool {
		if prefix != "" && truthy(account) && strings.HasPrefix(name, prefix) && runeLen(name) > runeLen(prefix) {
			res = strings.TrimRight(prefix, "-") + "/" + runeSlice(name, runeLen(prefix), runeLen(name)) + "@" + pyStr(account)
			found = true
			return false
		}
		return true
	})
	_ = found
	return res
}
