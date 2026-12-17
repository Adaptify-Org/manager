package cli

import (
	"strings"
	"time"
)

// Only the UI owns this buffer. A model boundary cannot consume the first
// sentence while the person is still typing the rest of the same message.
const sentencePause = 2 * time.Second

type messageBatch struct {
	parts []string
	bytes int // includes a separator before the next sentence
	timer *time.Timer
}

func (b *messageBatch) delay() {
	if len(b.parts) == 0 {
		return
	}
	if b.timer == nil {
		b.timer = time.NewTimer(sentencePause)
	} else {
		b.timer.Reset(sentencePause)
	}
}

func (b *messageBatch) take() string {
	if b.timer != nil {
		b.timer.Stop()
	}
	text := strings.Join(b.parts, "\n")
	*b = messageBatch{}
	return text
}

func (ch *centerChat) stageMessage() {
	d := ch.direct
	text := ch.draft.GetText()
	if strings.TrimSpace(text) == "" {
		ch.flushMessages()
		return
	}
	d.batch.parts = append(d.batch.parts, text)
	d.batch.bytes += len(text) + 1
	d.batch.delay()
	ch.newDraft()
	ch.failure = ""
}

func (ch *centerChat) flushMessages() {
	d := ch.direct
	if d.stopping {
		return
	}
	text := d.batch.take()
	if text == "" {
		return
	}
	if ch.run != nil {
		d.session.Queue(text)
		return
	}
	// Only Enter submits text. A partly typed next sentence is still a draft.
	draft := ch.draft
	ch.sendHarness(text)
	ch.draft = draft
}

func (ch *centerChat) recallMessage() {
	d := ch.direct
	if n := len(d.batch.parts); n > 0 {
		text := d.batch.parts[n-1]
		d.batch.parts = d.batch.parts[:n-1]
		d.batch.bytes -= len(text) + 1
		if n == 1 {
			d.batch.take()
		}
		ch.draft.SetText(text, true)
	} else {
		ch.draft.SetText(d.session.TakeBack(), true)
	}
}

func (d *harnessView) queuePreview(limit int) ([]string, int) {
	parts := d.batch.parts
	queued, total := d.session.QueuePreview(max(0, limit-len(parts)))
	return append(queued, parts[max(0, len(parts)-limit):]...), total + len(parts)
}
