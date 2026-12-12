package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"time"

	"manager/internal/project"
	"manager/runtime"
)

// Only Manager's registry can originate a permission event. A model
// preview, answer, piped chat line or tool argument cannot decide it.
// Satisfies: F2.18.
func permissionTurn(parent context.Context, project project.Project, scanner *bufio.Scanner, interactive bool,
	invoke func(context.Context, eventSink) error, write eventSink) error {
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
	var process, seen string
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
			r, err := runtime.Read(project.Dir)
			if err != nil {
				continue
			}
			for _, q := range r.Permissions(false) {
				if q.Process != process || q.State != "pending" || q.ID == seen {
					continue
				}
				seen = q.ID
				if interactive {
					if err := promptPermission(project, scanner, q); err != nil {
						fmt.Fprintln(os.Stderr, err)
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

func promptPermission(p project.Project, scanner *bufio.Scanner, q runtime.Permission) error {
	fmt.Fprintf(os.Stderr, "\nManager permission %s\n%s  %s → %s  %s (%s)\n", q.ID, p.Name, q.Actor, targetLabel(q), q.Tool, q.Reason)
	if q.Tool == "manager.read" {
		fmt.Fprintln(os.Stderr, "The file contents will be sent to the model.")
	}
	if q.Tool == "manager.mount" {
		fmt.Fprintln(os.Stderr, "Mount for this run or save the mount. Inspection and reading require separate decisions.")
	}
	if q.Tool == "manager.workspace" {
		fmt.Fprintln(os.Stderr, "The model can list names, search for text and see matching line numbers and Git status for listed files under this path. Reading file text requires separate approval.")
	}
	if len(q.ID) < 6 {
		return fmt.Errorf("invalid permission ID")
	}
	code := q.ID[:6]
	fmt.Fprintf(os.Stderr, "Type once %s, run %s, always %s, or Enter to deny > ", code, code, code)
	decision, confirm := "deny", ""
	if scanner.Scan() {
		switch scanner.Text() {
		case "once " + code:
			decision = "once"
		case "run " + code:
			decision = "run"
		case "always " + code:
			v := q.Preview()
			fmt.Fprintf(os.Stderr, "New private file %s for all future runs\n%sType confirm %s to save > ", v.File, v.Content, code)
			if scanner.Scan() && scanner.Text() == "confirm "+code {
				decision, confirm = "always", v.Confirm
			}
		}
	}
	h, err := open(p)
	if err != nil {
		return err
	}
	_, err = h.Decide(q.ID, q.RequestID, decision, confirm)
	return err
}
