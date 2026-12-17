package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	"manager/runtime"
)

type signatureView struct {
	live   bool
	update *partnerBuild
	team   *partnerTeam
	partnerSignature
	replay                runtime.ChatReplay
	turnUsage             string
	wasEditing            bool
	page, confirm, notice string
	scroll, index         int
}

// A native CLI turn can include several inference requests. Do not equate
// its cumulative input counter with the model's occupied context window.
func (ch *centerChat) inspectContext(editing bool) {
	v := &signatureView{page: "context", wasEditing: editing}
	ch.inspect = v
	ch.editing = false
	if ch.session == nil {
		return
	}
	v.replay = ch.session.Replay()
	if len(ch.turns) == 0 {
		return
	}
	last := ch.turns[len(ch.turns)-1]
	v.turnUsage = "Last turn input: unknown"
	r, err := runtime.ReadStatus(ch.team.Dir)
	if err != nil || r.Revision != ch.revision {
		return
	}
	for i := len(r.Processes) - 1; i >= 0; i-- {
		p := r.Processes[i]
		if p.ID != last.Process || p.Actor != ch.key.actor || p.SessionID != ch.sessionID {
			continue
		}
		if p.Usage != nil && !p.Usage.InvalidCounters && p.Usage.Tokens != nil {
			v.turnUsage = fmt.Sprintf("Last turn input: %d tokens · not window usage", p.Usage.Tokens.Input)
		}
		break
	}
}

func (ch *centerChat) inspectSignature(editing bool) {
	s, err := ch.signature()
	if err != nil {
		ch.failure = "signature_unavailable"
		ch.editing = editing
		return
	}
	ch.signatureNotice = ""
	ch.inspect = &signatureView{partnerSignature: s, wasEditing: editing, index: len(s.log.Changes)}
	ch.editing = false
}

// Include the predecessor of the oldest visible entry so every diff has
// both sides even after the history window advances.
func (v *signatureView) first() int {
	if len(v.log.Changes) > 0 && v.log.Changes[0].Number > 1 {
		return 1
	}
	return 0
}
func (v *signatureView) at(i int) signatureRevision {
	if i == 0 {
		return signatureRevision{Cue: "base"}
	}
	return v.log.Changes[i-1]
}
func (ch *centerChat) signatureKey(key string) {
	v := ch.inspect
	v.notice = ""
	if v.update != nil {
		if key == "Esc" || key == "n" || key == "q" {
			ch.inspect = nil
			ch.editing = v.wasEditing
		}
		return
	}
	if ch.direct != nil && v.team != nil {
		if key == "y" {
			if err := ch.direct.session.SetActorStatus(v.team.status); err != nil {
				v.notice = err.Error()
				return
			}
			ch.direct.team = v.team
		} else if key != "Esc" && key != "n" && key != "q" {
			return
		}
		ch.inspect = nil
		ch.editing = v.wasEditing
		return
	}
	if ch.direct != nil && v.confirm != "" {
		if key == "y" {
			session := ch.direct.session
			if err := session.ChangeModel(v.confirm, session.Mode == "Live Bash"); err != nil {
				v.notice = err.Error()
				return
			}
			ch.reloadHarness()
		} else if key != "Esc" && key != "n" && key != "q" {
			return
		}
		ch.inspect = nil
		ch.editing = v.wasEditing
		return
	}
	if ch.direct != nil && ch.direct.undo && key == "y" {
		text, err := ch.direct.session.Undo(true)
		if err != nil {
			text = err.Error()
		}
		ch.direct.undo = false
		ch.inspect = nil
		ch.editing = v.wasEditing
		ch.signatureNotice = text
		return
	}
	if v.page == "context" && key != "Esc" && key != "q" && key != "h" {
		return
	}
	if v.confirm != "" {
		action := v.confirm
		v.confirm = ""
		if key != "y" {
			return
		}
		switch action {
		case "adapt":
			ch.adapt = true
		case "restore":
			ch.adapt = false
			ch.signatureNotice = ""
			if ch.changeSignature(v.partnerSignature, signatureRevision{Cue: v.at(v.index).Cue, Reason: "restore"}) != nil {
				v.notice = "Not saved · reopen /signature"
				return
			}
		}
		ch.inspect = nil
		ch.inspectSignature(v.wasEditing)
		return
	}
	switch key {
	case "Esc", "h", "q":
		ch.inspect = nil
		ch.editing = v.wasEditing
	case "a":
		if ch.adapt {
			ch.adapt = false
			ch.inspect = nil
			ch.inspectSignature(v.wasEditing)
			return
		}
		v.confirm = "adapt"
		v.scroll = 0
	case "H":
		v.page = "history"
		v.scroll = 0
	case "d":
		v.page = "diff"
		v.scroll = 0
	case "p":
		v.page = ""
		v.scroll = 0
		v.index = len(v.log.Changes)
	case "[", "]":
		if key == "[" {
			v.index = max(v.first(), v.index-1)
		} else {
			v.index = min(len(v.log.Changes), v.index+1)
		}
		v.page = "diff"
		v.scroll = 0
	case "r":
		if v.page == "diff" && v.at(v.index).Cue != v.log.current().Cue {
			v.confirm = "restore"
			v.scroll = 0
		}
	}
}

func cueText(id string) string {
	if id == "base" {
		return "No additional guidance"
	}
	return signatureCues[id]
}
func (c *center) drawSignature(v *signatureView, put func(int, tcell.Style, string), accent, warning tcell.Style, width, h int) {
	ch := c.chat
	now := v.log.current()
	sel := v.at(v.index)
	normal := tcell.StyleDefault
	muted := normal.Dim(true)
	var lines []chatLine
	add := func(style tcell.Style, text string) {
		for _, l := range wrapCenter(text, width) {
			lines = append(lines, chatLine{text: l, style: style})
		}
	}
	title := fmt.Sprintf("◆ Signature r%d · %s", now.Number, now.Cue)
	footer := "H log  d diff  a adapt  Esc back"
	if ch.adapt {
		footer = "H log  d diff  a pause  Esc back"
	}
	switch {
	case v.page == "context":
		title = "◆ Context · " + ch.key.actor
		footer = "j/k scroll  Esc back"
		if ch.direct != nil {
			if v.live {
				title = "◆ Partner · live inspection"
				footer = "F3/Esc back · j/k scroll"
				if ch.direct.panelOpen {
					footer = "F3 hide · Esc chat · j/k scroll"
					if ch.editing || ch.inspect == nil {
						footer = "F3 hide · wheel scroll"
					}
				}
				add(normal, ch.inspectPartner())
				break
			}
			if v.update != nil {
				title = "◆ Update Manager"
				footer = "y restart · Esc cancel"
				if ch.direct.session.Mode == "Live Bash" {
					footer = "y restart + live Bash · Esc cancel"
				}
			} else if v.team != nil {
				title = "◆ Share Actor status"
				footer = "y allow read-only · Esc cancel"
			} else if v.confirm != "" {
				title = "◆ Change model · " + ch.key.actor
				footer = "y confirm · Esc cancel"
				if ch.direct.session.Mode == "Live Bash" {
					footer = "y allow live Bash · Esc cancel"
				}
			} else if ch.direct.title != "" {
				title = "◆  Manager · " + ch.direct.title
			} else if ch.direct.undo {
				title = "◆ Undo · review files"
				footer = "y confirm · Esc cancel"
			} else if strings.HasPrefix(ch.direct.inspection, "Usage ") {
				title = "◆  Manager · Usage"
			} else if strings.HasPrefix(ch.direct.inspection, "Session ") {
				title = "◆  Manager · Help"
			}
			add(normal, ch.direct.inspection)
			break
		}
		tr := v.replay.Transcript
		label := "exchanges"
		if len(tr.History) == 1 {
			label = "exchange"
		}
		add(accent, fmt.Sprintf("Replay: %d %s", len(tr.History), label))
		if v.turnUsage != "" {
			add(normal, v.turnUsage)
		}
		if tr.Truncated {
			add(warning, "Oldest exchanges no longer replayed")
		}
		add(muted, "Manager history only · /signature for guidance")
		for i, x := range tr.History {
			add(accent, fmt.Sprintf("%d. You", i+1))
			add(normal, x.Prompt)
			var text string
			if json.Unmarshal(x.Answer, &text) != nil {
				text = string(x.Answer)
			}
			add(accent, ch.key.actor)
			add(normal, text)
		}
	case v.confirm == "adapt":
		title = "Allow automatic changes?"
		add(warning, "This chat can save a cue for future chats here. No new tools or permissions.")
		add(normal, "Choices: intent, evidence, brief, direct, base. Undo pauses changes.")
		footer = "y allow   Esc cancel"
	case v.confirm == "restore":
		title = fmt.Sprintf("Restore r%d and pause?", sel.Number)
		add(warning, cueText(sel.Cue))
		footer = "y restore   Esc cancel"
	case v.page == "history":
		title = "◆ Signature · history"
		for i := len(v.log.Changes); i >= v.first(); i-- {
			r := v.at(i)
			label := fmt.Sprintf("r%d · %s", r.Number, r.Cue)
			if i == v.index {
				label = "› " + label
			}
			add(accent, label)
			if r.Number > 0 {
				add(muted, r.At.Local().Format("02 Jan 15:04")+" · "+r.Reason)
			}
		}
		footer = "[ ] compare   p current   Esc back"
	case v.page == "diff":
		title = fmt.Sprintf("◆ Revision %d · %s", sel.Number, sel.Cue)
		if v.index > 0 {
			add(warning, "− "+cueText(v.at(v.index-1).Cue))
		}
		add(accent, "+ "+cueText(sel.Cue))
		if sel.Process != "" {
			add(normal, "Partner cited: "+sel.Reason)
			add(muted, "Source turn · "+sel.Process)
			add(muted, "Effect not evaluated.")
			for _, turn := range ch.turns {
				if turn.Process == sel.Process {
					add(accent, "Source exchange · in memory")
					add(muted, "You")
					add(normal, turn.Prompt)
					add(muted, turn.Model)
					add(normal, turn.Reply)
					break
				}
			}
		} else if sel.Number > 0 {
			add(muted, "Restored by operator")
		}
		footer = "[ ] browse  p current  Esc back"
		if sel.Cue != now.Cue {
			footer = "[ ] browse  r restore  p current"
		}
	default:
		status := "paused"
		if ch.adapt {
			status = "on"
		}
		add(muted, v.scope+" · auto "+status)
		add(normal, cueText(now.Cue))
		if ch.skillHint != "" {
			add(accent, "One turn · "+ch.skillHint)
		}
		if ch.split {
			add(accent, "One helper · "+ch.peer)
		}
		if ch.sentSignature.path != "" {
			add(muted, fmt.Sprintf("Last request · r%d", ch.sentSignature.log.current().Number))
		}
		if ch.session != nil && ch.session.Replay().Transcript.Truncated {
			add(warning, "Oldest exchanges no longer replayed")
		}
		add(accent, "Next turn · request.system")
		add(normal, v.system)
		add(accent, "Registered role")
		add(normal, v.role)
		add(accent, "Manager driver instruction")
		add(normal, v.instruction)
		add(muted, "Excludes provider internals, history and tool definitions.")
	}
	put(1, accent, title)
	c.pageSize = h - 5
	if v.notice != "" {
		c.pageSize--
		put(h-3, warning, v.notice)
	}
	v.scroll = min(v.scroll, max(0, len(lines)-c.pageSize))
	for i, l := range lines[v.scroll:min(len(lines), v.scroll+c.pageSize)] {
		put(3+i, l.style, l.text)
	}
	if v.page != "context" && width >= len(footer)+14 {
		footer += "    j/k scroll"
	}
	put(h-2, muted, footer)
}
