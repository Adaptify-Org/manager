// Satisfies: F1.11, F1.12, S2.7.6.
package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"manager/internal/direct"
	"manager/runtime"
)

type actorConnection struct {
	team     *partnerTeam
	actor    string
	tools    []string
	client   *runtime.Partner
	incoming chan *actorQuestion
}

type actorQuestion struct {
	from, body string
	ctx        context.Context
	allow      chan bool
	finished   chan string
	answering  bool // UI only
}

func (c *center) connectCommand(target string, editing bool) {
	ch := c.chat
	d := ch.direct
	if d.session.Owned() {
		c.notice = "This chat belongs to its Actor · /quit to release"
		return
	}
	if target == "off" {
		if err := d.session.SetMessaging(nil); err != nil {
			c.notice = err.Error()
			return
		}
		ch.disconnectActor()
		c.notice = "Actor messaging off"
		return
	}
	if d.link != nil {
		c.notice = "Use /connect off before switching Actor"
		return
	}
	fields := strings.Fields(target)
	if len(fields) != 2 || !d.session.CanInspectTeam() {
		c.notice = "Use /connect TEAM ACTOR in live GoHand"
		return
	}
	team, err := selectPartnerTeam(fields[0])
	if err != nil {
		c.notice = err.Error()
		return
	}
	r, err := team.snapshot()
	if err != nil || team.revision != r.Revision {
		c.notice = errTeamUnavailable.Error()
		return
	}
	name := fields[1]
	tools := r.PartnerTools(name)
	if len(tools) == 0 || r.Live(name) != nil {
		c.notice = "Choose a free MCP Actor with messaging grants"
		return
	}
	link := &actorConnection{team: team, actor: name, tools: tools, incoming: make(chan *actorQuestion, 1)}
	text := fmt.Sprintf("Connect %s as %s / %s?\nTools: %s\n", d.session.Model, team.Display(), name, strings.Join(tools, ", "))
	if slices.Contains(tools, "send") {
		text += "Direct sends can share text and incur costs without further approval. Incoming questions require /reply.\n"
	}
	if slices.Contains(tools, "request") {
		text += "Message requests use the team's operator permissions and may incur costs.\n"
	}
	d.inspection = text + "Peer details and replies may enter your provider and saved chat. No shell is shared. This chat only · /connect off to leave."
	ch.inspect = &signatureView{page: "context", wasEditing: editing, connect: link}
	ch.editing = false
}

func (ch *centerChat) connectActor(l *actorConnection) error {
	d := ch.direct
	if ch.pendingTurn() || d.link != nil || !d.session.CanInspectTeam() {
		return errors.New("cannot connect now")
	}
	r, err := l.team.snapshot()
	if err != nil || r.Revision != l.team.revision || !slices.Equal(r.PartnerTools(l.actor), l.tools) {
		return errTeamUnavailable
	}
	host, err := open(l.team.Project)
	if err != nil {
		return errTeamUnavailable
	}
	respond := d.session.ActorResponder()
	client, err := host.AttachPartner(d.ctx, l.actor, l.team.revision, func(ctx context.Context, from, body string) (string, error) {
		q := &actorQuestion{from: from, body: body, ctx: ctx, allow: make(chan bool, 1), finished: make(chan string, 1)}
		result := "Actor question expired or cancelled"
		defer func() { q.finished <- result }()
		select {
		case l.incoming <- q:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case allow := <-q.allow:
			if !allow {
				result = "Actor question declined"
				return "The recipient declined to reply.", nil
			}
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		current, err := l.team.snapshot()
		if err != nil || current.Revision != l.team.revision {
			return "", errTeamUnavailable
		}
		text, usage, err := respond(ctx, from, body)
		result = "Actor reply failed"
		if err == nil {
			result = "Answered " + from + " · isolated reply"
			if usage.Input > 0 {
				result += fmt.Sprintf(" · %d in / %d out", usage.Input, usage.Output)
			}
		}
		return text, err
	})
	if err != nil {
		return err
	}
	l.client = client
	err = d.session.SetMessaging(&direct.ActorMessaging{Actor: l.actor, Tools: l.tools, Valid: func(s string) bool { return runtime.UniqueFields([]byte(s)) }, Call: func(ctx context.Context, tool, raw string) (string, error) {
		current, err := l.team.snapshot()
		if err != nil || current.Revision != l.team.revision {
			return "", errTeamUnavailable
		}
		return client.Call(ctx, tool, raw)
	}})
	if err != nil {
		client.Close()
		return err
	}
	d.link = l
	return nil
}

func (ch *centerChat) disconnectActor() {
	d := ch.direct
	if d.link == nil {
		return
	}
	d.link.client.Close()
	d.link = nil
	d.question = nil
}

func (ch *centerChat) reviewQuestion(editing bool) {
	d := ch.direct
	q := d.question
	if q == nil || q.ctx.Err() != nil || q.answering {
		return
	}
	d.title = "Actor question"
	d.inspection = fmt.Sprintf("From %s to %s · %s\n\nSend this question to %s for one reply? May incur costs. No history, Bash or tools. The answer goes to the sender.\n\nUntrusted question:\n%s", q.from, d.link.actor, d.link.team.Display(), d.session.Model, q.body)
	ch.inspect = &signatureView{page: "context", wasEditing: editing, question: q}
	ch.editing = false
}
