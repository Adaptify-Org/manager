// Satisfies: S2.7.6.
package cli

import (
	"context"
	"strings"

	"manager/internal/direct"
)

type modelCatalog struct {
	source direct.ModelSource
	ids    []string
	err    error
}

type runnerPicker struct {
	sources []direct.ModelSource
	tab     int
	pending <-chan modelCatalog
	cancel  context.CancelFunc
}

func (m *chatMenu) stopCatalog() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.pending = nil
}

func (ch *centerChat) loadCatalog(tab int) {
	m, d := ch.menu, ch.direct
	m.stopCatalog()
	m.tab, m.index = tab, 0
	m.providerIDs, m.catalogError = []string{}, ""
	load := d.session.Catalog(m.sources[tab])
	if load == nil {
		m.catalogError = "Model discovery needs GoHand"
		return
	}
	ctx, cancel := context.WithCancel(d.ctx)
	result := make(chan modelCatalog, 1)
	m.cancel, m.pending = cancel, result
	// Each tab owns its channel. A late reply cannot replace another catalog.
	target := m.sources[tab]
	go func() {
		pinned, err := target.Pin(ctx)
		if err != nil {
			result <- modelCatalog{err: err}
			return
		}
		ids, err := load(ctx)
		result <- modelCatalog{source: pinned, ids: ids, err: err}
	}()
}

func (m *chatMenu) finishCatalog(r modelCatalog) {
	m.stopCatalog()
	m.index = 0
	if r.err != nil {
		m.catalogError = r.err.Error()
		return
	}
	if len(m.sources) > m.tab {
		m.sources[m.tab] = r.source
	}
	m.providerIDs = r.ids
}

func (m *chatMenu) runnerTabs() string {
	var labels []string
	for i, s := range m.sources {
		label := s.String()
		if i == m.tab {
			label = "[" + label + "]"
		}
		labels = append(labels, label)
	}
	if len(labels) > 2 {
		return strings.Join(labels, " · ")
	}
	return strings.Join(labels, "   ") + "   ← →"
}

func (c *center) reviewModel(s direct.ModelSource, id string, editing bool) bool {
	ch := c.chat
	ch.editing = editing
	if ch.pendingTurn() {
		c.notice = "Available after this turn"
		return false
	}
	text, err := ch.direct.session.ReviewModel(s, id)
	if err != nil {
		c.notice = err.Error()
		return false
	}
	ch.direct.inspection = text
	ch.inspect = &signatureView{page: "context", wasEditing: editing, confirm: id, source: s}
	ch.editing = false
	return false
}
