package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	"manager/runtime"
)

// One foreground request. The draft and reply belong to this terminal,
// never to status rows, history or a board note. Only y dispatches it.
// Satisfies: S2.7.2.
type centerTask struct {
	boardEvent                         bool
	attempt                            *privateAttempt
	onFinish                           func(string)
	destination, prompt, status, reply string
	scroll                             int
	cancel                             context.CancelFunc
	done                               chan runtime.TaskResponse
}

func (c *center) draftTask(prompt string) {
	row := c.selected()
	destination := row.title + " · " + row.team.Display() + " (" + row.team.ID + ") · no board"
	if c.client != nil {
		destination = c.actor + " · " + c.client.team.Display() + " · " + c.address.Project + "\nWorkspace  " + string(c.address.WorkspaceID)
	}
	c.task = &centerTask{destination: destination, prompt: prompt, status: "Review task"}
}

func (c *center) result() <-chan runtime.TaskResponse {
	if c.task == nil {
		return nil
	}
	return c.task.done
}

// Copy the entire target before leaving the UI goroutine. Board tasks use
// the same Host and Inbox as the read, including the original binding.
func (c *center) startTask() {
	t, row, link := c.task, c.selected(), c.client
	actor := row.title
	req := map[string]any{"version": 1, "request_id": "center-" + rand.Text(), "input": map[string]string{"prompt": t.prompt}}
	if link != nil {
		actor = c.actor
		req["project"] = c.address.Project
		req["workspace_id"] = c.address.WorkspaceID
		req["scope"] = "."
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.finish(runtime.TaskResponse{Status: "refused", Error: "invalid_request"})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan runtime.TaskResponse, 1)
	t.cancel, t.done, t.status, t.scroll = cancel, done, "Running", 0
	t.prompt = ""
	go func() {
		if link != nil {
			done <- link.host.RunAPITask(ctx, actor, bytes.NewReader(data), link.revision, link.Inbox, nil)
			return
		}
		h, err := open(row.team)
		if err != nil {
			done <- runtime.TaskResponse{Status: "refused", Error: "registry_unavailable"}
			return
		}
		done <- h.RunTaskObserved(ctx, actor, bytes.NewReader(data), &row.revision, nil)
	}()
}

func (t *centerTask) stopAndWait() {
	if t.done != nil {
		t.cancel()
		response := <-t.done
		if t.onFinish != nil {
			t.finish(response)
		}
	}
}

func (t *centerTask) finish(response runtime.TaskResponse) {
	if t.cancel != nil {
		t.cancel()
	}
	t.done, t.prompt, t.status, t.scroll = nil, "", response.Status, 0
	if t.onFinish != nil {
		t.onFinish(t.status)
		t.onFinish = nil
	}
	if response.Error != "" {
		t.reply = response.Error
		return
	}
	if json.Unmarshal(response.Result, &t.reply) != nil {
		t.reply = string(response.Result)
	}
}

func (c *center) taskKey(key string) {
	t := c.task
	switch {
	case t.done != nil:
		if key == "x" {
			t.status = "Cancelling"
			t.cancel()
		}
	case t.prompt != "" && key == "y":
		c.startTask()
	case key == "Esc" || key == "h" || key == "q":
		c.task = nil
		if key == "Esc" && t.prompt != "" {
			c.edit("Task")
			c.editor.SetText(t.prompt)
		} else {
			c.refresh()
		}
	}
}

func (c *center) drawTask(put func(int, tcell.Style, string), accent tcell.Style, width, height int) {
	t := c.task
	put(1, accent, "◆  MANAGER   /   "+t.status)
	hint := "h back   q close"
	body := t.reply
	if t.done != nil {
		hint = "x cancel"
		body = "Waiting for a reply…"
	} else if t.prompt != "" {
		hint = "y send   Esc edit   q discard"
		body = t.prompt + "\n\nUses your provider account."
	}
	lines := wrapCenter(t.destination+"\n\n"+strings.ReplaceAll(body, "\t", "  "), width)
	c.pageSize = height - 6
	t.scroll = min(t.scroll, max(0, len(lines)-c.pageSize))
	if len(lines) > c.pageSize {
		put(2, accent, fmt.Sprintf("%d–%d of %d  ·  j/k scroll", t.scroll+1, t.scroll+c.pageSize, len(lines)))
	}
	for i, line := range lines[t.scroll:min(len(lines), t.scroll+c.pageSize)] {
		put(3+i, tcell.StyleDefault, line)
	}
	put(height-2, accent.Underline(true), hint)
}
