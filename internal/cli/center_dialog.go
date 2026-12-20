// Satisfies: S2.7.6. A question belongs to one UI review, never to the
// transcript. Button captions, keys and actions are local constants.
package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
)

type dialogButton struct{ key, label string }
type partnerDialog struct {
	title   string
	buttons []dialogButton
}
type dialogHit struct {
	x, y, width int
	key         string
}
type versionReview struct {
	list   releaseList
	action string
}

func (ch *centerChat) dialog() partnerDialog {
	v, d := ch.inspect, ch.direct
	if v == nil || d == nil || v.live {
		return partnerDialog{}
	}
	cancel := dialogButton{"Esc", "cancel"}
	later := dialogButton{"Esc", "later"}
	switch {
	case v.checkPlans:
		return partnerDialog{"Allow plan checks for this chat?", []dialogButton{{"y", "allow"}, cancel}}
	case v.clearChat:
		return partnerDialog{"Clear chat?", []dialogButton{{"y", "clear"}, cancel}}
	case v.versions != nil:
		review := v.versions
		box := partnerDialog{title: "Manager versions"}
		if !ch.pendingTurn() && len(d.commands) == 0 {
			if _, err := review.list.target("install"); err == nil && review.action != "rollback" {
				box.buttons = append(box.buttons, dialogButton{"i", "install"})
			}
			if _, err := review.list.target("rollback"); err == nil && review.action != "install" {
				box.buttons = append(box.buttons, dialogButton{"u", "undo"})
			}
		}
		if review.action == "rollback" {
			box.title = "Undo Manager update?"
		} else if review.action == "install" {
			box.title = "Install Manager update?"
		}
		box.buttons = append(box.buttons, dialogButton{"Esc", "close"})
		return box
	case v.clarify != nil:
		return partnerDialog{"Assistant question", []dialogButton{{"y", "yes"}, {"n", "no"}, later}}
	case v.question != nil:
		return partnerDialog{"Actor question", []dialogButton{{"y", "reply"}, {"n", "decline"}, later}}
	case v.signIn != nil:
		return partnerDialog{"Sign-in paused", []dialogButton{{"y", "retry"}, later}}
	case v.connect != nil:
		return partnerDialog{"Connect Actor?", []dialogButton{{"y", "connect"}, cancel}}
	case v.team != nil:
		return partnerDialog{"Share Actor status?", []dialogButton{{"y", "allow"}, cancel}}
	case v.confirm != "":
		label := "confirm"
		if d.session.Mode == "Live Bash" {
			label = "allow live Bash"
		}
		return partnerDialog{"Change model?", []dialogButton{{"y", label}, cancel}}
	case d.undo:
		return partnerDialog{"Undo file edits?", []dialogButton{{"u", "undo"}, cancel}}
	}
	return partnerDialog{}
}

func (c *center) reviewVersions(action string, editing bool) {
	ch := c.chat
	d := ch.direct
	r, err := localVersions(d.build.path)
	if err != nil {
		c.notice = err.Error()
		return
	}
	text := r.description()
	if action != "versions" {
		id, err := r.target(action)
		if err != nil {
			c.notice = err.Error()
			return
		}
		text = fmt.Sprintf("Replace %s with %s?", r.installed.id(), id[:12])
	}
	if !ch.pendingTurn() && len(d.commands) == 0 {
		text += "\n\nInstall selects the latest build. Undo selects the previous one. Changes affect all terminals. Idle terminals may restart; drafts and active work defer restart."
	}
	d.inspection = text
	d.undo = false
	d.releaseNotice = ""
	ch.inspect = &signatureView{page: "context", wasEditing: editing, versions: &versionReview{list: r, action: action}}
	ch.editing = false
}

// Only a passive inspector or the Board list can be behind a review.
// Keep the exact selection and scroll state, including on expiry.
func (ch *centerChat) restoreReview(v *signatureView) {
	if ch.inspect == nil && ch.menu == nil && (v.priorMenu != nil || v.priorInspector != nil) {
		ch.menu, ch.inspect, ch.editing = v.priorMenu, v.priorInspector, false
	}
}
func (c *center) dialogAction(key string) {
	ch := c.chat
	v := ch.inspect
	d := ch.direct
	if v == nil {
		return
	}
	defer ch.restoreReview(v)
	if key == "Esc" || key == "q" || key == "n" && v.question == nil && v.clarify == nil {
		ch.editing = v.wasEditing
		ch.inspect = nil
		d.undo = false
		return
	}
	if v.checkPlans {
		if key == "y" {
			ch.inspect = nil
			ch.editing = v.wasEditing
			if v.priorInspector != nil {
				v.priorInspector.scroll = 0
			}
			d.usage.approved = true
			d.checkPlans()
		}
		return
	}
	if v.clearChat {
		if key == "y" {
			c.clearChat()
		}
		return
	}
	if q := v.clarify; q != nil {
		if (key == "y" || key == "n") && q == d.clarify && !d.stopping && ch.run != nil {
			d.clarify = nil
			ch.run.status = "Waiting for model"
			ch.inspect = nil
			ch.editing = v.wasEditing
			q.Answer(key == "y")
		}
		return
	}
	if rv := v.versions; rv != nil {
		if ch.pendingTurn() || len(d.commands) > 0 {
			return
		}
		action := "rollback"
		if key == "i" {
			action = "install"
		} else if key != "u" {
			return
		}
		if rv.action != "versions" && rv.action != action {
			return
		}
		id, err := rv.list.target(action)
		if err == nil {
			err = rv.list.activate(id)
		}
		if err != nil {
			v.notice = err.Error()
			return
		}
		d.releaseNotice = "Installed " + id[:12] + " · /update to resume"
		d.noticeUntil = time.Now().Add(20 * time.Second)
		ch.inspect = nil
		ch.editing = v.wasEditing
		return
	}
	if d.undo && key == "u" || v.signIn != nil && key == "r" {
		key = "y"
	}
	ch.signatureKey(key)
}

func (c *center) dialogKey(k *tcell.EventKey, box partnerDialog) {
	v := c.chat.inspect
	n := len(box.buttons)
	switch k.Key() {
	case tcell.KeyEscape:
		c.dialogAction("Esc")
	case tcell.KeyEnter:
		c.dialogAction(box.buttons[(v.choice+n-1)%n].key)
	case tcell.KeyRight, tcell.KeyTab:
		v.choice = (v.choice + 1) % n
	case tcell.KeyLeft, tcell.KeyBacktab:
		v.choice = (v.choice + n - 1) % n
	case tcell.KeyDown:
		v.scroll++
	case tcell.KeyUp:
		v.scroll = max(0, v.scroll-1)
	case tcell.KeyRune:
		if k.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) != 0 {
			return
		}
		switch key := string(k.Rune()); key {
		case "j":
			v.scroll++
		case "k":
			v.scroll = max(0, v.scroll-1)
		case "h":
			v.choice = (v.choice + n - 1) % n
		case "l":
			v.choice = (v.choice + 1) % n
		case "q", "n", "y", "u", "i", "r":
			c.dialogAction(key)
		}
	}
}

// A beveled, high-contrast message box. The text area scrolls independently;
// neither untrusted body text nor its length can displace the buttons.
func (c *center) drawDialog(s tcell.Screen, box partnerDialog) {
	paintDialog(s, c.chat.inspect, c.chat.direct.inspection, box)
}
func paintDialog(s tcell.Screen, v *signatureView, text string, box partnerDialog) {
	w, h := s.Size()
	width := min(72, w-2)
	lines := wrapCenter(text, width-6)
	height := min(h-2, max(9, len(lines)+8))
	x, y := (w-width)/2, (h-height)/2
	body := tcell.StyleDefault.Reverse(true)
	navy := tcell.StyleDefault.Bold(true)
	light, shade := body.Bold(true), body
	if os.Getenv("NO_COLOR") == "" && s.Colors() > 0 {
		body = tcell.StyleDefault.Background(tcell.ColorSilver).Foreground(tcell.ColorBlack)
		navy = tcell.StyleDefault.Background(tcell.ColorNavy).Foreground(tcell.ColorWhite).Bold(true)
		light = body.Foreground(tcell.ColorWhite)
		shade = body.Foreground(tcell.ColorGray)
	}
	s.HideCursor()
	for i := 0; i < height; i++ {
		line(s, x+1, y+i+1, width, tcell.StyleDefault.Background(tcell.ColorBlack), strings.Repeat(" ", width))
		line(s, x, y+i, width, body, strings.Repeat(" ", width))
		line(s, x, y+i, 1, light, "▌")
		line(s, x+width-1, y+i, 1, shade, "▐")
	}
	line(s, x, y, width, light, strings.Repeat("▀", width))
	line(s, x, y+height-1, width, shade, strings.Repeat("▄", width))
	line(s, x+1, y+1, width-2, navy, strings.Repeat(" ", width-2))
	line(s, x+2, y+1, width-8, navy, "?  "+box.title)
	line(s, x+width-5, y+1, 3, body.Bold(true), "[×]")
	v.hits = []dialogHit{{x + width - 5, y + 1, 3, "Esc"}}
	size := height - 7
	v.scroll = min(v.scroll, max(0, len(lines)-size))
	for i, row := range lines[v.scroll:min(len(lines), v.scroll+size)] {
		line(s, x+3, y+3+i, width-6, body, row)
	}
	hint := "Click or ← →   Enter choose"
	if len(lines) > size {
		hint = fmt.Sprintf("j/k scroll  %d–%d of %d", v.scroll+1, v.scroll+size, len(lines))
	}
	if v.notice != "" {
		hint = v.notice
	}
	line(s, x+2, y+height-4, width-4, body.Bold(true), hint)
	total := len(box.buttons) - 1
	for _, button := range box.buttons {
		total += len(button.key) + len(button.label) + 5
	}
	compact := total > width-2
	if compact {
		total -= len(box.buttons) * 2
	}
	left := x + (width-total)/2
	for i, b := range box.buttons {
		selected := i == (v.choice+len(box.buttons)-1)%len(box.buttons)
		text := b.key + " " + b.label
		if compact && len(box.buttons) == 3 && b.key == "Esc" {
			text = "Esc"
		}
		if !compact {
			text = " " + text + " "
		}
		style := body.Bold(true)
		if selected {
			style = navy
		}
		n := len(text) + 2
		row := y + height - 2
		line(s, left, row, 1, light, "▛")
		line(s, left+1, row, n-2, style, text)
		line(s, left+n-1, row, 1, shade, "▟")
		v.hits = append(v.hits, dialogHit{left, row, n, b.key})
		left += n + 1
	}
}

func (ch *centerChat) previewQuestion() bool {
	d := ch.direct
	return d != nil && (d.dockView == nil || !d.dockView.focus) && d.clarify != nil && !d.stopping && !d.deferred && ch.inspect == nil && ch.menu == nil && ch.editing && ch.draft.GetTextLength() == 0 && len(d.batch.parts) == 0
}
func (ch *centerChat) reviewClarification() {
	d := ch.direct
	if d.clarify == nil || d.stopping {
		return
	}
	d.deferred = true
	d.undo = false
	d.inspection = "Your answer goes to the model, not to Manager permissions.\n\n" + d.clarify.Question
	ch.inspect = &signatureView{page: "context", wasEditing: ch.editing, clarify: d.clarify}
	ch.editing = false
}
func (c *center) drawQuestionPreview(s tcell.Screen) {
	v := &signatureView{notice: "Click or Enter · typing edits draft"}
	paintDialog(s, v, c.chat.direct.clarify.Question, partnerDialog{"Assistant question", []dialogButton{{"Enter", "answer"}, {"Esc", "later"}}})
	c.chat.direct.previewHits = v.hits
}
