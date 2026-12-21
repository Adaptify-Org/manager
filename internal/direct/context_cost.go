package direct

import (
	"fmt"
	"strings"

	gohand "github.com/SARTHAK2511/GoHand"
)

// Illustrative replacement, not a budget or a command to restart. Rates are
// the standard-speed snapshot in docs/cache-or-restart.html (2026-12-20).
const replayExample int64 = 20_000

type ReplayHint struct {
	Input, Cached  int64
	Reasoning      int64
	ReasoningKnown bool
	Effort         string
	TwiceK         int64 // 2 × (write/read − 1); retain the half step without rounding
	Basis          string
	// Window is the model's context window, 0 when unknown.
	Window          int64
	EstimatedWindow bool
}

func replayHint(protocol, model string, m gohand.Meter) ReplayHint {
	if !m.CacheKnown || m.Input <= 0 || m.Input > 1<<40 || m.Cached < 0 || m.Cached > m.Input {
		return ReplayHint{}
	}
	h := ReplayHint{Input: m.Input, Cached: m.Cached}
	model = strings.ToLower(model)
	// Only match known model IDs. A gateway alias or a plan's model picker
	// label is not sufficient to guess the billing model.
	switch protocol {
	case "chatgpt", "openai-responses", "openai-chat", "":
		switch model {
		case "gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-6.1-terra":
			if protocol == "chatgpt" {
				h.TwiceK = 38
			} else {
				h.TwiceK = 48
			}
		case "gpt-6-astra", "gpt-6-sol", "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-luna", "gpt-5.6-terra":
			if protocol == "chatgpt" {
				h.TwiceK = 18
			} else {
				h.TwiceK = 23
			}
		case "gpt-5.5", "gpt-5.4", "gpt-5.3-codex":
			if protocol != "chatgpt" {
				h.TwiceK = 18
			}
		}
		if protocol == "chatgpt" {
			h.Basis = "Codex credits proxy, not plan usage"
		} else {
			h.Basis = "OpenAI standard rates (API proxy)"
			if h.Input > 272000 {
				h.TwiceK = 0
			}
		}
	case claudeProtocol, "anthropic":
		// The main Claude Code subscription conversation normally uses 1h
		// writes. Direct Anthropic uses the default 5m ephemeral cache.
		var readDiscount int64
		switch model {
		case "claude-opus-5-5", "claude-sonnet-5-5":
			readDiscount = 20
		case "claude-fable-5-1", "claude-fable-5-2":
			readDiscount = 40
		case "claude-haiku-5-5":
			if h.Input <= 100000 {
				readDiscount = 10
			}
		case "claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-sonnet-4-6", "claude-sonnet-5", "claude-haiku-4-5", "claude-haiku-4-5-20251001":
			readDiscount = 10
		}
		if readDiscount > 0 {
			if protocol == claudeProtocol {
				h.TwiceK = 4*readDiscount - 2
				h.Basis = "Claude Code 1h API proxy, not plan usage"
			} else {
				h.TwiceK = 5*readDiscount/2 - 2
				h.Basis = "Anthropic 5m API proxy"
			}
		}
	}
	return h
}

// Compare a warm replay with a cold replacement, then hits on both sides.
// A previous miss need not recur: never extrapolate the last miss rate.
func (h ReplayHint) FirstCheaper() int64 {
	if h.TwiceK == 0 || h.Input <= replayExample || h.Cached == 0 {
		return 0
	}
	return 1 + h.TwiceK*replayExample/(2*(h.Input-replayExample))
}

func (h ReplayHint) Short() string {
	var parts []string
	if h.Effort != "" {
		parts = append(parts, "effort "+h.Effort)
	}
	if h.ReasoningKnown {
		parts = append(parts, fmt.Sprintf("reasoning %d", h.Reasoning))
	}
	if h.Input == 0 {
		return strings.Join(parts, " | ")
	}
	// The agent has no other gauge of how full its context is: without
	// this it guesses, and ends turns early or runs into the limit.
	size := "context " + kilo(h.Input)
	if h.Window > 0 {
		size += " of "
		if h.EstimatedWindow {
			size += "~"
		}
		size += fmt.Sprintf("%s (%d%%)", kilo(h.Window), 100*h.Input/h.Window)
	}
	parts = append(parts, size, fmt.Sprintf("last cached %d%%", 100*h.Cached/h.Input))
	label := strings.Join(parts, " | ")
	if n := h.FirstCheaper(); n > 0 {
		if n == 1 {
			label += " | vs warm: fresh 20K cheaper now (est.)"
		} else {
			label += fmt.Sprintf(" | vs warm: fresh 20K cheaper from ~%d calls", n)
		}
		label += " (replay only)"
	}
	return label
}

func (h ReplayHint) Explain() string {
	if h.FirstCheaper() == 0 {
		return ""
	}
	return fmt.Sprintf("Warm vs fresh 20K: cheaper from call %d (replay only)\n%s · K=%g. Assumes %d tokens stay cached vs a ready 20K replay written once, then cached. Equal output assumed. Extra reasoning, summary or retrieval can delay savings.", h.FirstCheaper(), h.Basis, float64(h.TwiceK)/2, h.Input)
}

func kilo(n int64) string {
	if n >= 1_000_000 && n%1_000_000 == 0 {
		return fmt.Sprintf("%dM", n/1_000_000)
	}
	return fmt.Sprintf("%dK", (n+500)/1000)
}
