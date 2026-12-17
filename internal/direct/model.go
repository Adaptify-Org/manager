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

// Ask before changing model, including when a previous launch already trusted
// this directory. The old session's grant is never a grant to another model.
func (chat *Chat) ModelChangePrompt(id string) (string, error) {
	c := chat.c
	if c == nil || c.engine == nil || c.switchModel == nil {
		return "", errors.New("model switching requires GoHand")
	}
	if !c.live && c.Tools["shell"] != nil {
		return "", errors.New("private Git copy: start a new session with --model ID")
	}
	if id == "" || len(id) > 512 || id != strings.TrimSpace(id) || display(id) != id || strings.ContainsAny(id, "\r\n\t") {
		return "", errors.New("invalid model ID")
	}
	if id == c.modelID {
		return "", errors.New("already using this model")
	}
	if chat.Pending() != 0 {
		return "", errors.New("withdraw queued messages before switching models")
	}
	text := fmt.Sprintf("Start a fresh chat with %s?", id)
	if c.session == nil {
		text += "\nThis replaces the ephemeral history."
	} else {
		text += "\nNo history is transferred. Saved chats stay on their original model."
	}
	if c.gateway != nil {
		text += "\nRemember this model here after its first successful turn."
	}
	if c.live {
		text += "\nAllow live Bash as you for this chat, including file and network access and sending AGENTS.md?"
	}
	return text, nil
}

// ChangeModel runs between turns, following confirmation in the terminal.
func (chat *Chat) ChangeModel(id string, allowLive bool) error {
	if _, err := chat.ModelChangePrompt(id); err != nil {
		return err
	}
	c := chat.c
	if c.live && !allowLive {
		return errors.New("confirm live Bash for the new model first")
	}
	if err := c.switchModel(id); err != nil {
		return err
	}
	chat.c.actorStatus = nil
	chat.Model = id
	if c.session != nil {
		chat.ID = c.session.id
	}
	return nil
}

func (c *conversation) startModel(o options, bindingBase, id string) error {
	e := c.engine
	lookup, estimate, err := o.modelWindow(e.base, e.key, id)
	if err != nil {
		return err
	}
	state := new(engineState)
	if c.live {
		state.Instructions = projectInstructions(c.cwd) + skillCatalog(c.skills)
	}
	// Prepare and bind the replacement before releasing the current lock.
	if old := c.session; old != nil {
		next, err := openSession(o.scope(), o.branch, "", false)
		if err != nil {
			return err
		}
		if err := next.bind(c.Harness, bindingBase, e.key, id); err != nil {
			next.close()
			return err
		}
		next.saved.Engine = state
		c.session = next
		old.close()
	}
	c.Harness.Resume(harness.Transcript{})
	e.state, e.lookup, e.estimate = state, lookup, estimate
	c.modelID = id
	if c.undo != nil {
		c.undo = &undoLog{}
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
