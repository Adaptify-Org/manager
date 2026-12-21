// Satisfies: S2.7.6.
package direct

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"manager/internal/privatejson"
)

const (
	planModel    = "gpt-6.3-astra"
	gatewayModel = "gpt-6-luna"
)

func explicitAPI() bool {
	return os.Getenv("MANAGER_BASE_URL") != "" || os.Getenv("MANAGER_API_KEY") != "" || os.Getenv("MANAGER_MODEL") != ""
}

// A gateway is always supplied by this process, never by a catalog or session.
func localGateway() (string, string) {
	local, token := os.Getenv("KB_OPENAI_BASE_URL"), os.Getenv("KB_API_KEY_OPENAI")
	u, err := url.Parse(local)
	if err != nil || token == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || local != u.Scheme+"://"+u.Host+"/v1" {
		return "", ""
	}
	switch u.Hostname() {
	case "127.0.0.1", "::1", "localhost":
		return local, token
	}
	return "", ""
}

// ModelSource is a connection choice, not a credential. Catalog strings can
// select a model ID but never a connection. Pin the account through review.
type ModelSource struct {
	protocol, binding string
}

func (s ModelSource) String() string {
	switch s.protocol {
	case claudeProtocol:
		return "Claude"
	case "chatgpt":
		return "ChatGPT"
	case "openai-chat":
		return "Gateway"
	default:
		return ""
	}
}

func source(protocol, base, key string) ModelSource {
	return ModelSource{protocol, fingerprint(protocol, base, key)}
}

func (s ModelSource) resolve() (string, string, error) {
	if explicitAPI() {
		return "", "", errors.New("explicit API configuration: use the current connection")
	}
	var base, key string
	switch s.protocol {
	case claudeProtocol:
		var err error
		base, key, err = claudeIdentity(context.Background())
		if err != nil {
			return "", "", err
		}
	case "chatgpt":
		var err error
		base = chatGPTBase
		key, err = chatGPTIdentity()
		if err != nil {
			return "", "", err
		}
	case "openai-chat":
		base, key = localGateway()
	}
	if key == "" || s != source(s.protocol, base, key) {
		return "", "", errors.New("connection unavailable or changed; reopen /model")
	}
	return base, key, nil
}

// Folder selection is independent of model history and shell trust. Older
// builds can still read choices.json. Never store an endpoint or account ID.
type runnerChoice struct{ Protocol, Binding string }

func (o *options) chooseRunner(p *preferences, in io.Reader, out io.Writer) (bool, error) {
	if o.terminal == nil || o.plain || o.protocol != "openai-chat" || o.providerSet || o.action != "" || o.classic || o.repo != "" || o.ephemeral || explicitAPI() {
		return false, nil
	}
	choice, err := privatejson.Read[runnerChoice](p.dir+"/runner.json", 4096)
	if err != nil {
		return false, err
	}
	if o.task != nil && !o.setup && choice.Protocol == "" {
		if err := o.task.inheritRunner(p, choice); err != nil {
			return false, err
		}
		if choice.Protocol != "" {
			o.saveRunner = choice
		}
	}
	base, token := localGateway()
	binding := func(protocol, key string) string { return fingerprint(p.dir, protocol, key) }
	gatewayBinding := binding("openai-chat", fingerprint(base, token))
	if !o.setup && choice.Protocol == "openai-chat" {
		if token == "" || choice.Binding != gatewayBinding {
			return false, errors.New("gateway changed; run manager --setup")
		}
		return false, nil
	}
	if !o.setup && choice.Protocol == "" && (o.latest || o.resume != "" || o.model != "") {
		return false, nil
	}
	if !o.setup && choice.Protocol == claudeProtocol {
		o.protocol = claudeProtocol
		o.planBinding = choice.Binding
		if o.planBinding == "" {
			return false, errors.New("invalid saved connection; run manager --setup")
		}
		return false, nil
	}
	account, err := chatGPTIdentity()
	if !o.setup && choice.Protocol != "" {
		if choice.Protocol == "chatgpt" && err == nil && account == "" {
			return false, errors.New("saved ChatGPT sign-in expired or missing; run manager harness login with the same account, then retry · manager --setup to change connections")
		}
		if err != nil || account == "" || choice.Protocol != "chatgpt" || choice.Binding != binding("chatgpt", account) {
			return false, errors.New("saved connection changed; run manager --setup")
		}
		o.protocol = "chatgpt"
		o.planBinding = account
		return false, nil
	}
	hasPlan := err == nil && account != ""
	_, clientErr := claudeExecutable()
	offerClaude := (o.setup || o.task != nil) && clientErr == nil
	if !hasPlan && !offerClaude {
		if o.setup && token != "" && choice.Protocol != "" {
			o.saveRunner = &runnerChoice{"openai-chat", gatewayBinding}
		}
		return false, nil
	}
	fmt.Fprintln(out, "Choose the default connection for this folder · change with manager --setup")
	if hasPlan {
		fmt.Fprintln(out, "  1  ChatGPT · Manager sign-in · "+planModel)
	}
	if token != "" {
		fmt.Fprintln(out, "  2  Local gateway · requests may be billed")
	}
	if offerClaude {
		fmt.Fprintln(out, "  3  "+claudeNotice)
	}
	if hasPlan {
		fmt.Fprint(out, "Connection [1] · /quit cancels: ")
	} else {
		fmt.Fprint(out, "Connection · /quit cancels: ")
	}
	input, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		return true, nil
	}
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "", "1", "chatgpt", "3", "claude":
		if name := strings.ToLower(strings.TrimSpace(input)); name == "3" || name == "claude" {
			if !offerClaude {
				return false, errors.New("choose a listed connection number")
			}
			o.protocol = claudeProtocol
		} else {
			if !hasPlan {
				return false, errors.New("choose a listed connection number")
			}
			o.protocol = "chatgpt"
			o.planBinding = account
		}
		if o.setup {
			// Re-selecting the plan must not erase a gateway's model preference.
			prev, err := loadPreferences(false)
			if err != nil {
				return false, err
			}
			*p = prev
			p.Trust = ""
			p.changed = true
		}
		if o.protocol == "chatgpt" {
			o.saveRunner = &runnerChoice{o.protocol, binding(o.protocol, account)}
		}
	case "2", "gateway":
		if token == "" {
			return false, ErrNoProvider
		}
		o.saveRunner = &runnerChoice{o.protocol, gatewayBinding}
	case "/quit":
		return true, nil
	default:
		return false, errors.New("choose a listed connection number")
	}
	return false, nil
}

func (r *runnerChoice) save(dir string) error {
	if r == nil {
		return nil
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeState(dir, "runner.json", data)
}

func (chat *Chat) activeSource() ModelSource {
	if chat.c == nil || chat.c.engine == nil || !chat.c.interactive || chat.c.launch.repo != "" || explicitAPI() {
		return ModelSource{}
	}
	e := chat.c.engine
	if e.protocol == "chatgpt" || e.protocol == claudeProtocol {
		return source(e.protocol, e.base, e.key)
	}
	if base, key := localGateway(); e.protocol == "openai-chat" && key != "" && base == e.base && key == e.key {
		return source(e.protocol, base, key)
	}
	return ModelSource{}
}

// Sources does no discovery request. Only the selected tab asks for a catalog.
func (chat *Chat) Sources() []ModelSource {
	active := chat.activeSource()
	if active.protocol == "" {
		return []ModelSource{{}}
	}
	result := []ModelSource{active}
	if active.protocol != "openai-chat" {
		if base, key := localGateway(); key != "" {
			result = append(result, source("openai-chat", base, key))
		}
	}
	if active.protocol != "chatgpt" {
		if id, err := chatGPTIdentity(); err == nil && id != "" {
			result = append(result, source("chatgpt", chatGPTBase, id))
		}
	}
	if active.protocol != claudeProtocol && !chat.c.launch.trace && !chat.c.launch.autoCompact && chat.c.launch.catalog == "" {
		if _, err := claudeExecutable(); err == nil {
			result = append(result, ModelSource{protocol: claudeProtocol})
		}
	}
	return result
}

// Only probe Claude when the user explicitly selects that tab. Pin the
// account in the background picker result, never via a model-supplied ID.
func (s ModelSource) Pin(ctx context.Context) (ModelSource, error) {
	if s.protocol != claudeProtocol || s.binding != "" {
		return s, nil
	}
	base, id, err := claudeIdentity(ctx)
	if err != nil {
		return s, err
	}
	return source(claudeProtocol, base, id), nil
}

// Snapshot the engine before the UI starts background catalog work. The
// returned function never observes a mutable conversation or its transcript.
func (chat *Chat) Catalog(s ModelSource) func(context.Context) ([]string, error) {
	if chat.c == nil || chat.c.engine == nil {
		return nil
	}
	e := chat.c.engine
	base, key, protocol := e.base, e.key, e.protocol
	alternate := s.protocol != "" && s != chat.activeSource()
	return func(ctx context.Context) ([]string, error) {
		if s.protocol == claudeProtocol || s.protocol == "" && protocol == claudeProtocol {
			return claudeCatalog(ctx), nil
		}
		b, k, proto := base, key, protocol
		if alternate {
			var err error
			b, k, err = s.resolve()
			if err != nil {
				return nil, err
			}
			proto = s.protocol
		}
		if proto == "chatgpt" {
			return chatGPTModels(ctx, k)
		}
		return modelList(ctx, b, k, proto)
	}
}

func (o options) bindingBase(base string) string {
	if o.protocol == "openai-chat" || o.protocol == "" {
		return base
	}
	return o.protocol + ":" + base
}

func (chat *Chat) describeRunner() {
	if s := chat.c.session; s != nil {
		chat.account = s.usage.Account
	}
	e := chat.c.engine
	if e == nil {
		return
	}
	chat.Connection = chat.activeSource().String()
	chat.Runtime = "GoHand · " + e.protocol
	if e.protocol == claudeProtocol {
		chat.Connection = "Claude"
		chat.Runtime = "Claude Code · subscription"
		if e.effort != "" {
			chat.Runtime += " · effort " + e.effort
		}
	}
	if e.protocol == "chatgpt" {
		chat.Connection = "ChatGPT"
		chat.Runtime = "GoHand · OpenAI Responses · ChatGPT · effort " + e.effort
	}
}
