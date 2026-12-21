package direct

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientPlanChecks(t *testing.T) {
	home := fakeClaude(t)
	t.Setenv("CODEX_HOME", "")
	bin := filepath.Join(home, ".local", "bin")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude-b", "last-rate-limits.json"), `{}`)
	write(filepath.Join(bin, "claude"), `#!/bin/sh
set -eu
[ -z "${ANTHROPIC_API_KEY-}${CLAUDE_CODE_OAUTH_TOKEN-}${OPENAI_API_KEY-}${MANAGER_API_KEY-}" ] || exit 1
case "${CLAUDE_CONFIG_DIR-default}" in default) name=one;; */.claude-b) name=two;; *) exit 2;; esac
case "$*" in
 *'auth status --json') printf '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max","email":"%s@example.org","orgId":"org","configDirectory":"/fixture"}\n' "$name";exit;;
 *'--input-format stream-json'*) ;;
 *) exit 3;;
esac
read line
case "$line" in *'"subtype":"get_usage","skip_behaviors":true'*) ;; *) exit 4;; esac
[ -z "${CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC-}" ] || exit 5
limits=null
if [ "$name" = one ]; then limits='{"seven_day":{"utilization":38}}';fi
printf '{"type":"control_response","response":{"request_id":"plan","subtype":"success","response":{"rate_limits_available":true,"rate_limits":%s}}}\n' "$limits"
`)
	write(filepath.Join(bin, "codex"), `#!/bin/sh
set -eu
[ "$*" = 'app-server --stdio' ] && [ -z "${MANAGER_API_KEY-}${OPENAI_API_KEY-}" ] || exit 1
read init
echo '{"id":1,"result":{}}'
read ready
read request
case "$request" in *'account/rateLimits/read'*) ;; *) exit 2;; esac
echo '{"id":2,"result":{"ordinaryUsageAllowed":true,"accountId":"private-org","rateLimits":{"primary":{"windowDurationMins":10080,"usedPercent":29},"planType":"pro"}}}'
`)
	write(filepath.Join(home, ".cli-proxy-api", "claude-duplicate.json"), `{"type":"claude","email":"one@example.org","organization_uuid":"org"}`)
	write(filepath.Join(home, ".cli-proxy-api", "codex-duplicate.json"), `{"type":"codex","account_id":"private-org"}`)
	got := CheckAccountPlans(t.Context())
	for _, want := range []string{"Claude MAX · default\n7d  62% left", "Claude MAX · .claude-b\nSigned in · quota unknown", "Codex PRO · CLI\n7d  71% left"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "gateway") || strings.Contains(got, "@") || strings.Contains(got, "private-org") {
		t.Fatal(got)
	}
}
