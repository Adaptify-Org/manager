// Satisfies: S2.7.6.
package direct

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"manager/internal/harness"
	"manager/internal/provider"
)

// Each model gets its own exact-ID lookup and optional local estimate.
func (o options) modelWindow(base, key, id string) (func(context.Context) int64, int64, error) {
	var lookup func(context.Context) int64
	var err error
	if o.protocol == claudeProtocol {
		return func(context.Context) int64 { return 0 }, 0, nil
	}
	if o.protocol == "chatgpt" {
		var once sync.Once
		var capacity int64
		lookup = func(ctx context.Context) int64 {
			once.Do(func() {
				token, err := chatGPTToken(key, false)
				if err == nil {
					if remote, err := provider.ModelWindow(chatGPTBase, token, id); err == nil {
						capacity = remote(ctx)
					}
				}
			})
			return capacity
		}
	} else {
		lookup, err = provider.ModelWindow(base, key, id)
		if err != nil {
			return nil, 0, fmt.Errorf("set MANAGER_BASE_URL, MANAGER_API_KEY and MANAGER_MODEL: %w", err)
		}
		if o.protocol == "anthropic" {
			lookup = func(context.Context) int64 { return 0 }
		}
	}
	var estimate int64
	if o.catalog != "" {
		estimate, err = provider.CatalogWindow(o.catalog, id)
	}
	return lookup, estimate, err
}

func validModelID(id string) bool {
	return id != "" && len(id) <= 512 && id == strings.TrimSpace(id) && display(id) == id && !strings.ContainsAny(id, "\r\n\t") && !strings.HasPrefix(id, "/")
}

// Ask before changing model, including when a previous launch already trusted
// this directory. The old session's grant is never a grant to another model.
func (chat *Chat) ModelChangePrompt(id string) (string, error) {
	return chat.ReviewModel(ModelSource{}, id)
}

// ReviewModel and SelectModel both verify the source pinned when the picker
// opened. A supplied catalog ID cannot change the route or grant tools.
func (chat *Chat) ReviewModel(s ModelSource, id string) (string, error) {
	if chat.Owned() {
		return "", errActorPinned
	}
	c := chat.c
	if c == nil || c.engine == nil || c.switchTo == nil {
		return "", errors.New("model switching requires GoHand")
	}
	if !c.live && c.Tools["shell"] != nil {
		return "", errors.New("private Git copy: start a new session with --model ID")
	}
	if !validModelID(id) {
		return "", errors.New("invalid model ID")
	}
	active := chat.activeSource()
	alternate := s.protocol != "" && s != active
	if s.protocol != "" {
		if active.protocol == "" {
			return "", errors.New("use the current connection")
		}
		if _, _, err := s.resolve(); err != nil {
			return "", err
		}
	}
	if (!alternate && c.engine.protocol == claudeProtocol) || s.protocol == claudeProtocol {
		if c.launch.trace || c.launch.autoCompact || c.launch.catalog != "" {
			return "", errors.New("start manager --claude without trace, compaction or catalog overrides")
		}
		if !claudeModel(id) {
			return "", errClaudeModel
		}
	}
	if !alternate && id == c.modelID {
		return "", errors.New("already using this model")
	}
	if chat.Pending() != 0 {
		return "", errors.New("withdraw queued messages before switching models")
	}
	text := fmt.Sprintf("Continue this chat with %s?", id)
	if alternate {
		text = fmt.Sprintf("%s → %s · continue with %s?\nAllow the new connection to use this conversation, including tool inputs, results and the working Desk? The next message sends the working context.", active, s, id)
		if s.protocol == claudeProtocol {
			text += "\n" + claudeNotice
		} else if s.protocol == "openai-chat" {
			text += "\nLocal gateway · requests may be billed."
		} else {
			text += "\nManager sign-in · OpenAI Responses."
		}
	} else if active.protocol != "" {
		text = active.String() + " · " + text
		if active.protocol == claudeProtocol {
			text += "\n" + claudeNotice
		}
	}
	if alternate && c.session != nil {
		text += "\nThe original stays saved on its connection."
	}
	if c.gateway != nil && !alternate {
		text += "\nRemember this model here after its first successful turn."
	}
	if c.live {
		text += "\nAllow live Bash as you for this chat, including file and network access and sending AGENTS.md?"
	}
	return text, nil
}

// ChangeModel runs between turns, following confirmation in the terminal.
func (chat *Chat) ChangeModel(id string, allowLive bool) error {
	return chat.SelectModel(ModelSource{}, id, allowLive)
}

func (chat *Chat) SelectModel(s ModelSource, id string, allowLive bool) error {
	if _, err := chat.ReviewModel(s, id); err != nil {
		return err
	}
	c := chat.c
	if c.live && !allowLive {
		return errors.New("confirm live Bash for the new model first")
	}
	o := c.launch
	e := *c.engine
	alternate := s.protocol != "" && s != chat.activeSource()
	if alternate {
		base, key, err := s.resolve()
		if err != nil {
			return err
		}
		o.protocol, o.effort = s.protocol, ""
		if o.protocol == "chatgpt" {
			o.effort = "high"
		}
		e.base, e.key, e.protocol, e.effort = base, key, o.protocol, o.effort
	}
	lookup, estimate, err := o.modelWindow(e.base, e.key, id)
	if err != nil {
		return err
	}
	// Stage the entire change before touching the live chat. Last input and
	// window measurements belong to the previous model, not to the replay.
	t := c.Transcript()
	t.Last = harness.Tokens{}
	bindingBase := c.bindingBase
	if e.state == nil {
		e.state = new(engineState)
	}
	if alternate {
		bindingBase = o.bindingBase(e.base)
		e.state, err = c.transferReplay(&t, e.protocol)
		if err != nil {
			return err
		}
	}
	staged := *c.Harness
	if err := staged.Resume(t); err != nil {
		return err
	}
	if old := c.session; old != nil {
		if alternate {
			// Each provider has a separate lock, usage ledger, trace and binding.
			if old.saveFailed || len(c.Context) > len(old.saved.Transcript.History) {
				if err := old.save(c.Harness); err != nil {
					return fmt.Errorf("cannot save original chat: %w", err)
				}
			}
			next, err := openSession(o.scope(), o.branch, "", false)
			if err != nil {
				return err
			}
			next.followTask(o)
			if err := next.bind(&staged, bindingBase, e.key, id); err != nil {
				next.close()
				return err
			}
			next.saved.Engine = e.state
			if err := next.save(&staged); err != nil {
				next.close()
				return err
			}
			c.session = next
			old.close()
		} else {
			// Keep the existing lock, native snapshot and usage. Never relax bind
			// on resume: only this confirmed switch may change the model fingerprint.
			next := *old
			next.saved.Model = id
			next.saved.Binding = old.binding(bindingBase, e.key, id)
			next.saved.Engine = e.state
			if err := next.save(&staged); err != nil {
				return err
			}
			*old = next
		}
	}
	*c.Harness = staged
	if alternate {
		c.gateway = nil
	}
	c.configureSwitch(o, bindingBase, e.key)
	e.lookup, e.estimate = lookup, estimate
	*c.engine = e
	c.modelID = id
	c.actorStatus = nil
	c.messaging = nil
	c.pane, c.paneWrite = nil, false
	chat.Model = id
	if l := o.task; l != nil {
		l.ShowWorker(id, l.window)
	}
	chat.describeRunner()
	if c.session != nil {
		chat.ID = c.session.id
	}
	return nil
}

// Save only after a completed turn. An unavailable ID must not replace a
// working default, nor should an older chat overwrite a newer account choice.
func (p *preferences) rememberModel(id string) error {
	current, err := loadPreferences(false)
	if err != nil {
		return err
	}
	if current.Gateway != p.Gateway || current.Model != p.Model {
		return errors.New("gateway choice changed in another session")
	}
	current.Model, current.changed = id, true
	if err := current.save(); err != nil {
		return err
	}
	*p = current
	return nil
}
