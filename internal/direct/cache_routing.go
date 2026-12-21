package direct

import (
	"crypto/rand"
	"fmt"
	"strings"
)

// Only use OpenAI-specific fields on OpenAI or the configured local gateway.
// A compatible endpoint may reject them. The gateway also understands session
// affinity for non-OpenAI upstreams, without changing their JSON schemas.
func cacheRouting(base, key, model string) (promptKey, sessionHeader bool) {
	switch strings.TrimRight(base, "/") {
	case chatGPTBase:
		return true, false
	case "https://openrouter.ai/api/v1":
		return false, true
	}
	if local, token := localGateway(); token != "" && base == local && key == token {
		slug := strings.ToLower(model)
		if i := strings.LastIndexByte(slug, '/'); i >= 0 {
			slug = slug[i+1:]
		}
		family, _, _ := strings.Cut(slug, "-")
		switch family {
		case "gpt", "codex", "o1", "o3", "o4":
			return true, true
		}
		return false, true
	}
	return false, false
}

// Never send the actual Manager session ID or use an account-wide identifier.
func (c *conversation) classicRoutingID() string {
	var id string
	if c.session != nil {
		id = fingerprint("manager-classic-route-v1", c.session.id)[:32]
	} else {
		if c.classicRouteID == "" {
			var b [16]byte
			rand.Read(b[:])
			c.classicRouteID = fmt.Sprintf("%x", b)
		}
		id = c.classicRouteID
	}
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}
