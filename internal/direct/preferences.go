package direct

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"syscall"

	"manager/internal/privatejson"
)

// Only interactive launches consult this file. It is not part of a session,
// and cannot provide a URL, credential or command. An account change invalidates
// the model selection. A replaced folder or changed model invalidates trust.
type preferences struct {
	Gateway, Model, Trust string
	dir                   string
	changed               bool
}

func loadPreferences(reset bool) (preferences, error) {
	dir, err := stateDir("preferences", "")
	if err != nil {
		return preferences{}, err
	}
	if reset {
		return preferences{dir: dir, changed: true}, nil
	}
	p, err := privatejson.Read[preferences](dir+"/choices.json", 4096)
	if err != nil {
		return preferences{}, err
	}
	p.dir = dir
	return *p, nil
}
func (p preferences) save() error {
	if p.dir == "" || !p.changed {
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(b) > 4096 {
		return fmt.Errorf("model name too long")
	}
	return writeState(p.dir, "choices.json", b)
}
func fingerprint(values ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(values, "\x00"))))
}

// Never mix a partial explicit configuration with the gateway's key.
func (p *preferences) connection(in io.Reader, out io.Writer, interactive bool, override string) (base, key, model string, canceled bool) {
	base, key, model = os.Getenv("MANAGER_BASE_URL"), os.Getenv("MANAGER_API_KEY"), os.Getenv("MANAGER_MODEL")
	if !interactive || base != "" || key != "" || model != "" {
		if override != "" {
			model = override
		}
		return
	}
	local, token := os.Getenv("KB_OPENAI_BASE_URL"), os.Getenv("KB_API_KEY_OPENAI")
	u, err := url.Parse(local)
	if err != nil || token == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	switch u.Hostname() {
	case "127.0.0.1", "::1", "localhost":
	default:
		return
	}
	if local != u.Scheme+"://"+u.Host+"/v1" {
		return
	}
	binding := fingerprint(p.dir, local, token)
	if p.Gateway == binding && p.Model != "" {
		if override != "" {
			return local, token, override, false
		}
		return local, token, p.Model, false
	}
	choice := "gpt-6-luna"
	if override != "" {
		choice = override
	}
	fmt.Fprintf(out, "Local gateway %s · KB_API_KEY_OPENAI · requests may be billed.\nModel [%s] · Enter to accept, or type another ID, /quit to cancel: ", local, display(choice))
	line, err := bufio.NewReader(in).ReadString('\n')
	line = strings.TrimSpace(line)
	if err != nil || line == "/quit" {
		return "", "", "", true
	}
	if line != "" {
		choice = line
	}
	if override == "" {
		p.Model, p.Gateway, p.changed = choice, binding, true
	}
	return local, token, choice, false
}

func (p *preferences) chooseShell(in io.Reader, out io.Writer, cwd, base, key, id string) bool {
	var trust string
	if info, err := os.Stat("."); err == nil && p.dir != "" {
		stat := info.Sys().(*syscall.Stat_t)
		trust = fingerprint(p.dir, base, key, id, fmt.Sprint(stat.Dev), fmt.Sprint(stat.Ino))
		if p.Trust == trust {
			return true
		}
	}
	fmt.Fprintf(out, "Live Bash in %q · commands run as you, can access other files and the network, and send output and local AGENTS.md to the model.\n", cwd)
	if trust != "" {
		fmt.Fprint(out, "Trust this folder for this model? [y] remember · [once] this time · [Enter] chat only: ")
	} else {
		fmt.Fprint(out, "Allow for this session? [y/N] ")
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		p.Trust, p.changed = trust, true
		return true
	case "once":
		return true
	default:
		return false
	}
}
