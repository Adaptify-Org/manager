package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"manager/internal/project"
	"manager/runtime"
)

// Only Manager's registry can originate a permission event. A model
// preview, answer, piped chat line or tool argument cannot decide it.
// pending reads the registry's pending permissions. At a terminal no
// prompt starts once the turn is cancelled. A themed session's prompt
// owns the screen while it waits, and shows its heading amber.
// Satisfies: F2.18, S1.13.1.
func permissionTurn(parent context.Context, project project.Project, in *input, interactive bool, pending func() []runtime.Permission,
	invoke func(context.Context, eventSink) error, write eventSink, th *theme) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	events := make(chan sessionEvent)
	done := make(chan error, 1)
	go func() {
		done <- invoke(ctx, func(e sessionEvent) error {
			select {
			case events <- e:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var process string
	// seen holds each request already shown: the turn's own and those of
	// the teammates answering its messages may wait at the same time.
	seen := make(map[string]bool)
	for {
		select {
		case err := <-done:
			return err
		case e := <-events:
			if e.Type == "started" {
				process = e.ProcessID
			}
			if err := write(e); err != nil {
				cancel()
				<-done
				return err
			}
		case <-tick.C:
			if process == "" {
				continue
			}
			for _, q := range pending() {
				if q.Process != process && q.Parent != process || q.State != "pending" || seen[q.ID] {
					continue
				}
				if interactive && ctx.Err() != nil {
					// Ctrl-C has cancelled the turn, which expires the
					// request as it ends.
					break
				}
				seen[q.ID] = true
				if interactive {
					if err := promptPermission(ctx, project, in, q, th); err != nil {
						th.say(visible(err.Error()) + "\n")
					}
				} else if err := write(sessionEvent{Type: "permission", Permission: &q}); err != nil {
					cancel()
					<-done
					return err
				}
			}
		}
	}
}

// promptPermission asks the operator at the terminal. A line answers it
// only if it arrives while the prompt is on screen. Ctrl-C ends the turn,
// and with it the prompt; the end of the turn expires the request. The
// end of input denies it, and the turn goes on.
func promptPermission(ctx context.Context, p project.Project, in *input, q runtime.Permission, th *theme) error {
	if len(q.ID) < 6 {
		return fmt.Errorf("invalid permission ID %q: find it with manager permissions, then run manager approve or manager deny", q.ID)
	}
	code := q.ID[:6]
	th.hold()
	defer th.release()
	th.say(th.heading(permissionPrompt(p, q, code)))
	in.ask()
	defer in.withdraw()
	// ended says whether the prompt got no line: the end of input or of
	// the turn. The prompt then goes, and its own line ends here.
	ended := func(ok bool) bool {
		if !ok {
			in.withdraw()
			th.say("\n")
		}
		return !ok
	}
	decision, confirm := "deny", ""
	if answer, ok := in.answer(ctx); !ended(ok) {
		switch string(answer) {
		case "once " + code:
			decision = "once"
		case "run " + code:
			decision = "run"
		case "always " + code:
			v := q.Preview()
			th.say(fmt.Sprintf("New private file %s for all future runs\n%sType confirm %s to save > ", visible(v.File), visibleLines(v.Content), code))
			if again, ok := in.answer(ctx); !ended(ok) && string(again) == "confirm "+code {
				decision, confirm = "always", v.Confirm
			}
		}
	}
	// The next line is the conversation's.
	in.withdraw()
	if ctx.Err() != nil {
		return nil
	}
	h, err := open(p)
	if err != nil {
		return err
	}
	_, err = h.Decide(q.ID, q.RequestID, decision, confirm)
	return err
}

// permissionPrompt is what the operator reads before typing a code. Every
// field shows in visible form: the model chose the path, the mount and
// the reason, and none of them may rewrite the prompt it appears in.
func permissionPrompt(p project.Project, q runtime.Permission, code string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nManager permission %s\n%s  %s → %s  %s (%s)\n",
		visible(q.ID), visible(p.Name), visible(q.Actor), visible(targetLabel(q)), visible(q.Tool), visible(q.Reason))
	if q.Parent != "" {
		// A teammate answering this session's message asks, not the
		// session's own Actor.
		thread := ""
		if q.Thread != "" {
			thread = " on thread " + visible(q.Thread)
		}
		fmt.Fprintf(&b, "Asked by %s, which answers a message this session sent%s.\n", visible(q.Actor), thread)
	}
	switch q.Tool {
	case "manager.read":
		b.WriteString("The file contents will be sent to the model.\n")
	case "manager.mount":
		b.WriteString("Mount for this run or save the mount. Inspection and reading require separate decisions.\n")
	case "manager.workspace":
		b.WriteString("The model can list names, search for text and see matching line numbers and Git status for listed files under this path. Reading file text requires separate approval.\n")
	}
	code = visible(code)
	fmt.Fprintf(&b, "Type once %s, run %s, always %s, or Enter to deny > ", code, code, code)
	return b.String()
}
