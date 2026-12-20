package cli

import (
	"context"
	"time"

	"manager/internal/direct"
)

type usagePanel struct {
	visible  bool
	approved bool // manual checks only; cleared with the chat
	pending  chan string
	text     string
	plans    chan string
	report   string
	checked  time.Time
}

func (d *harnessView) refreshUsage() {
	if !d.usage.visible || d.usage.pending != nil {
		return
	}
	done := make(chan string, 1)
	d.usage.pending = done
	read := d.session.AccountUsageReader()
	go func() { done <- read() }()
}

// Only a manual action can check providers. Local refreshes stay offline.
func (ch *centerChat) reviewPlans() {
	d := ch.direct
	if !d.usage.visible || d.usage.plans != nil || !ch.panelTabsAvailable() || ch.menu != nil {
		return
	}
	if d.usage.approved {
		if ch.inspect != nil {
			ch.inspect.scroll = 0
		}
		d.checkPlans()
		return
	}
	d.undo = false
	d.inspection = "Allow manual checks for all Claude Code, Codex CLI and unmatched ~/.cli-proxy-api accounts in this chat?\n\nPress r or click Recheck to refresh without asking again. No automatic checks.\n\nOfficial clients use their own sign-ins. For unmatched gateway accounts, Manager sends the stored access token only to its own provider (api.anthropic.com or chatgpt.com). No model prompts or account switching. Results stay in this terminal."
	ch.inspect = &signatureView{page: "context", checkPlans: true, wasEditing: ch.editing, priorInspector: ch.inspect}
	ch.editing = false
}

func (d *harnessView) checkPlans() {
	if !d.usage.approved || !d.usage.visible || d.usage.plans != nil {
		return
	}
	if d.dock != nil {
		d.dock.scroll = 0
	}
	ctx := d.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	result := make(chan string, 1)
	d.usage.plans = result
	go func() { result <- direct.CheckAccountPlans(ctx) }()
}
