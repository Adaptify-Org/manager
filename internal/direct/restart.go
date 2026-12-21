package direct

import (
	"context"
	"errors"
)

// RestartArgs reconstructs this chat, not the original launch (which could
// have requested a fork, a different model or the latest available session).
// Credentials remain in the original environment or Manager's own store.
func (chat *Chat) RestartArgs() ([]string, error) {
	if chat.TaskLabel != "" && (chat.c == nil || chat.c.launch.task == nil || !chat.c.launch.task.standalone) {
		return nil, errors.New("return to the task tree before updating")
	}
	if chat.Owned() {
		return nil, errActorPinned
	}
	c := chat.c
	if c == nil || c.session == nil {
		return nil, errors.New("cannot resume an ephemeral chat")
	}
	if !c.live && c.Tools["shell"] != nil {
		return nil, errors.New("finish the private Git copy before updating")
	}
	if chat.Pending() != 0 {
		return nil, errors.New("finish queued messages before updating")
	}
	o := c.launch
	args := []string{"harness", "--resume", c.session.id, "--model", c.modelID}
	if c.live {
		args = append(args, "--shell")
	} else {
		args = append(args, "--chat-only")
	}
	if o.protocol == "chatgpt" {
		args = append(args, "--chatgpt")
	} else if o.protocol != "" {
		args = append(args, "--provider", o.protocol)
	}
	if o.effort != "" {
		args = append(args, "--effort", o.effort)
	}
	if o.catalog != "" {
		args = append(args, "--model-catalog", o.catalog)
	}
	if o.trace {
		args = append(args, "--trace")
	}
	if o.verbose {
		args = append(args, "--verbose")
	}
	if o.autoCompact {
		args = append(args, "--auto-compact")
	}
	if !o.compact {
		args = append(args, "--compact=false")
	}
	if !o.stream {
		args = append(args, "--stream=false")
	}
	return args, nil
}

// A fresh chat may not have a checkpoint yet. Never exit on a failed save.
func (chat *Chat) SaveForRestart() ([]string, error) {
	args, err := chat.RestartArgs()
	if err != nil {
		return nil, err
	}
	return args, chat.c.session.save(chat.c.Harness)
}

// AutoRestartReady runs only between turns. Do not lose undo history or
// transient grants, or leave the session for a login/setup prompt.
func (chat *Chat) AutoRestartReady() bool {
	if _, err := chat.RestartArgs(); err != nil {
		return false
	}
	c := chat.c
	if c.actorStatus != nil || c.messaging != nil || c.undo != nil && (len(c.undo.stack) > 0 || len(c.undo.current) > 0) {
		return false
	}
	if c.launch.protocol == claudeProtocol {
		if c.engine == nil || explicitAPI() {
			return false
		}
		exe, err := claudeConnection(context.Background(), c.engine.key)
		return err == nil && exe == c.engine.base
	}
	if c.launch.protocol == "chatgpt" {
		account, err := chatGPTIdentity()
		return err == nil && account != "" && c.engine != nil && c.engine.key == account && !explicitAPI()
	}
	if explicitAPI() {
		return true
	}
	base, key := localGateway()
	p, err := loadPreferences(false)
	return err == nil && key != "" && validModelID(p.Model) && p.Gateway == fingerprint(p.dir, base, key)
}
