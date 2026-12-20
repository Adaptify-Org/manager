package cli

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"manager/runtime"
)

// Only the operator can enable participation. An Agentfile, Board text,
// an invitation, and opening a shell window are not activation grants.
func actorParticipation(args []string) error {
	if len(args) < 3 {
		return errors.New(actorUsage)
	}
	team, err := selectPartnerTeam(args[1])
	if err != nil {
		return err
	}
	r, err := team.snapshot()
	if err != nil {
		return err
	}
	p := r.Live(args[2])
	h, err := open(team.Project)
	if err != nil {
		return err
	}
	if p == nil && args[0] == "pause" && len(args) == 3 {
		if err = h.PauseStandby(args[2]); err != nil {
			return err
		}
		fmt.Println(args[2], "· offline activation cancelled")
		return nil
	}
	if p == nil || p.Definition.Agent.Driver != "harness" {
		return errors.New("open the Actor window first")
	}
	if args[0] == "pause" && len(args) == 3 {
		if err = h.Listen(p.Actor, p.ID, nil); err != nil {
			return err
		}
		fmt.Println(p.Actor, "· Board turns off · manual work unaffected")
		return nil
	}
	f := flag.NewFlagSet("actor listen", flag.ContinueOnError)
	from := f.String("from", "", "trusted Actor names separated by commas")
	turns := f.Int("turns", 0, "maximum paid Board turns (1–32)")
	duration := f.Duration("for", 0, "maximum lifetime up to 24h")
	shell := f.Bool("allow-shell", false, "also allow native shell during these turns")
	if args[0] != "listen" || f.Parse(args[3:]) != nil || f.NArg() != 0 || *from == "" || *turns <= 0 || *duration <= 0 {
		return errors.New(actorUsage)
	}
	g := runtime.Participation{From: strings.Split(*from, ","), Until: time.Now().UTC().Add(*duration), Remaining: *turns, Shell: *shell}
	if err = h.Listen(p.Actor, p.ID, &g); err != nil {
		return err
	}
	fmt.Printf("%s · up to %d paid Board turns from %s until %s · native shell: %t · manager actor pause %s %s\n", p.Actor, g.Remaining, *from, g.Until.Local().Format(time.RFC3339), g.Shell, team.ID, p.Actor)
	return nil
}

// The terminal goroutine owns admission so a wake cannot displace drafts,
// grouped input, review dialogs, queued steering, cancellations or shutdown.
func (a *terminalApp) tryBoardTurn(now time.Time) bool {
	if a.partner == nil || a.active != a.partner || a.partner.pasting || a.native || a.discardPaste || a.mouse.down || a.workspace.picking || a.dock.focus || a.dock.review != nil || a.dock.closing || a.dock.pasting || a.dock.dragging {
		return false
	}
	ch := a.partner.chat
	d := ch.direct
	if d.actorLease == nil || d.ctx.Err() != nil || d.actorLease.Context().Err() != nil || now.Sub(d.auto.quietSince) < commandPause || ch.pendingTurn() || d.stopping || ch.pausedIdea != nil || ch.failure != "" || ch.menu != nil || ch.inspect != nil || ch.diff != nil || ch.draft.GetTextLength() != 0 || d.session.Pending() != 0 || d.question != nil || d.signIn != nil || d.clarify != nil || len(d.commands) > 0 || d.restart != nil || d.board != nil && d.board.task != nil {
		return false
	}
	turn, err := d.actorLease.AdmitBoardTurn()
	if err != nil {
		ch.failure = "Board participation unavailable · check the Actor and registration"
		return true
	}
	if turn == nil {
		return false
	}
	ch.startHarness(turn.Label(), turn)
	return true
}
