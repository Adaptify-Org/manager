// Satisfies: S2.7.6.
package direct

import (
	"errors"
	"slices"
)

// EffortLevels is shared by the launcher and terminal command picker.
func EffortLevels() []string {
	return []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
}

// EffortChoices lists the levels this chat's connection accepts.
func (chat *Chat) EffortChoices() []string {
	if chat.c != nil && chat.c.engine != nil && chat.c.engine.protocol == claudeProtocol {
		return append([]string(nil), claudeEfforts...)
	}
	return EffortLevels()
}

// Effort reports the requested level, not a guarantee of provider support.
func (chat *Chat) Effort() string {
	if chat.c == nil || chat.c.engine == nil {
		return ""
	}
	e := chat.c.engine
	switch e.protocol {
	case "", "openai-chat", "openai-responses", "chatgpt", claudeProtocol:
		if e.effort == "" {
			return "default"
		}
		return e.effort
	}
	return ""
}

// SetEffort runs between turns. Keep /update and the next request in sync
// without changing the model, credentials, replay or saved preferences.
func (chat *Chat) SetEffort(level string) error {
	if chat.Effort() == "" {
		return errors.New("effort requires GoHand Chat or Responses, or Claude Code")
	}
	if level == "default" {
		level = ""
		if chat.c.engine.protocol == "chatgpt" {
			level = "high"
		}
	} else if !slices.Contains(chat.EffortChoices(), level) {
		if chat.c.engine.protocol == claudeProtocol {
			return errClaudeEffort
		}
		return errors.New("invalid reasoning effort")
	}
	chat.c.engine.effort, chat.c.launch.effort = level, level
	if p := chat.c.engine.protocol; p == "chatgpt" || p == claudeProtocol {
		chat.describeRunner()
	}
	return nil
}
