// A task-first launcher. Browsing, editing, closing and promotion need no
// provider or team. A task session is a foreground child of this launcher,
// never a cwd change in an existing chat.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"manager/internal/direct"
)

func taskTreeUI(args []string) error {
	if len(args) != 0 || !interactiveTerminal() {
		return errors.New("use manager tasks in a terminal")
	}
	store, err := direct.OpenTree()
	if err != nil {
		return err
	}
	return browseTasks(store, "", false, "")
}

// A nonempty target was confirmed in the task pane. Recheck that exact
// snapshot here and under the root lock, never a row number or title.
func browseTasks(store *direct.TreeStore, target string, fresh bool, back string) error {
	return browseTasksAt(store, target, fresh, back, "")
}

func browseTasksAt(store *direct.TreeStore, target string, fresh bool, back, selected string) error {
	v := treeView{store: store, folded: map[string]bool{}, window: currentTaskWindow()}
	v.window.back = back
	for {
		tree, err := store.Load()
		if err != nil {
			return err
		}
		next := v.selected()
		if selected != "" {
			next, selected = selected, ""
		}
		if target != "" {
			if requested := tree.FindStamp(target); requested != "" && !tree.Node(requested).Closed {
				next, v.mode, v.fresh = requested, "launch", fresh
			} else {
				v.notice = "Task changed · select again"
			}
			target = ""
		}
		v.show(tree, next)
		v.workers = store.Workers(tree)
		if tree.Unavailable > 0 {
			v.notice = fmt.Sprintf("%d workspace(s) need repair · w location", tree.Unavailable)
		}

		if v.mode != "launch" {
			err = v.browse()
			if err == nil && v.mode == "new-chat" {
				return runPartner(nil)
			}
			if err != nil || v.mode != "launch" {
				return err
			}
		}
		v.mode = ""
		path, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := exec.Command(path, "__task_partner", v.tree.Stamp(v.selected()), strconv.FormatBool(v.fresh), back)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		target, err = runTaskChat(cmd)
		fresh = strings.HasPrefix(target, "f") && len(target) == 65
		if len(target) == 65 {
			target = target[1:]
		}
		if err != nil {
			v.notice = "Task unavailable · check connection or use manager windows to find running work"
		}
	}
}

// A navigation request is just a fingerprint, not a command, task name or
// grant. Only consume it after the chat process (and its writer lease) exits.
func runTaskChat(cmd *exec.Cmd) (string, error) {
	f, err := os.CreateTemp("", "manager-selection-")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err = os.Remove(f.Name()); err != nil {
		return "", err
	}
	cmd.ExtraFiles = []*os.File{f}
	if err = cmd.Run(); err != nil {
		return "", err
	}
	var stamp [65]byte
	if _, err = f.ReadAt(stamp[:], 0); err != nil {
		return "", nil
	}
	return string(stamp[:]), nil
}

func taskPartner(args []string) error {
	if len(args) != 3 || args[2] != "" && !taskPaneID.MatchString(args[2]) {
		return errors.New("launch from manager tasks")
	}
	// Keep the return channel out of partner Bash and terminal children.
	syscall.CloseOnExec(3)
	result := os.NewFile(3, "task selection")
	if result == nil {
		return errors.New("launch from manager tasks")
	}
	defer result.Close()
	st, err := result.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != 0 || st.Sys().(*syscall.Stat_t).Nlink != 0 {
		return errors.New("launch from manager tasks")
	}
	stamp := args[0]
	fresh, err := strconv.ParseBool(args[1])
	if err != nil {
		return err
	}
	s, err := direct.OpenTree()
	if err != nil {
		return err
	}
	tree, err := s.Load()
	if err != nil {
		return err
	}
	id := tree.FindStamp(stamp)
	if id == "" {
		return errors.New("task changed · refresh first")
	}
	lease, err := s.Work(id, stamp)
	if err != nil {
		return err
	}
	defer lease.Close()
	window := currentTaskWindow()
	window.back = args[2]
	var dock terminalDock
	defer dock.stop()
	outline := newWorkOutline(s, tree, id)
	outline.window = window
	err = lease.RunPartner(func(ctx context.Context, session *direct.Chat) error {
		return harnessScreen(ctx, session, &dock, func(d *harnessView) error {
			d.outline = outline
			lease.ShowWorker(session.Model, window.address())
			outline.workers = s.Workers(tree)
			return nil
		})
	}, fresh)
	if err == nil && outline.target != "" {
		kind := "y"
		if outline.fresh {
			kind = "f"
		}
		_, err = result.WriteString(kind + outline.target)
	}
	return err
}

type treeRow struct {
	id     string
	link   string // nonempty only on a shortcut; id remains its source
	more   []bool
	branch bool
}

type treeView struct {
	window                       taskWindow
	workers                      map[string]direct.TaskWorker
	store                        *direct.TreeStore
	tree                         direct.TaskTree
	origin                       direct.TaskNode
	folded                       map[string]bool
	rows                         []treeRow
	cursor, top, scroll, page    int
	mode, notice                 string
	detail                       string
	artifact                     int
	editor                       *tview.TextArea
	fresh, pasting, invalidPaste bool
	paste                        []rune
}

func (v *treeView) selected() string {
	if v.cursor < 0 || v.cursor >= len(v.rows) {
		return ""
	}
	return v.rows[v.cursor].id
}
func (v *treeView) show(tree direct.TaskTree, selectID string) {
	v.tree = tree
	v.rows = v.rows[:0]
	v.cursor, v.scroll, v.artifact = 0, 0, 0
	v.detail = ""
	for id := tree.Node(selectID).Parent; id != ""; id = tree.Node(id).Parent {
		delete(v.folded, id)
	}
	var walk func(string, []bool)
	walk = func(id string, more []bool) {
		if id == selectID {
			v.cursor = len(v.rows)
		}
		n := tree.Node(id)
		children, links := n.Children, taskLinks(n)
		v.rows = append(v.rows, treeRow{id: id, more: more, branch: len(children)+len(links) > 0})
		if v.folded[id] {
			return
		}
		for i, child := range children {
			path := append(more[:len(more):len(more)], i+1 < len(children) || len(links) > 0)
			walk(child, path)
		}
		for i, dest := range links {
			path := append(more[:len(more):len(more)], i+1 < len(links))
			v.rows = append(v.rows, treeRow{id: id, link: dest, more: path})
		}
	}
	for _, id := range tree.Roots {
		walk(id, nil)
	}
}
func (v *treeView) browse() error {
	pressed := false
	s, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	if err = s.Init(); err != nil {
		return err
	}
	defer s.Fini()
	s.EnablePaste()
	s.EnableMouse()
	ctx, cancel := interrupt()
	defer cancel()
	events := make(chan tcell.Event)
	go s.ChannelEvents(events, ctx.Done())
	refresh := time.NewTicker(3 * time.Second)
	defer refresh.Stop()
	for {
		v.draw(s)
		select {
		case <-ctx.Done():
			return nil
		case <-refresh.C:
			if v.mode == "" {
				v.workers = v.store.Workers(v.tree)
			}
		case e, ok := <-events:
			if !ok {
				return nil
			}
			switch k := e.(type) {
			case *tcell.EventResize:
				s.Sync()
			case *tcell.EventMouse:
				if pressed && k.Buttons() == tcell.Button1 {
					continue
				}
				pressed = k.Buttons() == tcell.Button1
				if !v.pasting {
					if v.mode == "" {
						v.mouse(s, k)
					} else if v.mode == "work" && k.Buttons() == tcell.Button1 {
						x, y := k.Position()
						w, h := s.Size()
						if w >= 38 && h >= 12 && y == h-1 {
							switch {
							case x >= 1 && x < 7:
								v.launch(false)
								return nil
							case x >= 10 && x < 22:
								v.launch(true)
								return nil
							case x >= 25 && x < 35:
								v.mode = ""
							}
						}
					}
				}
			case *tcell.EventPaste:
				if !k.Start() && v.pasting && v.editor != nil {
					text := string(v.paste)
					if v.invalidPaste || len(text)+v.editor.GetTextLength() > direct.TaskLimit {
						v.notice = "Paste rejected · plain text up to 16 KiB"
					} else {
						v.editor.PasteHandler()(text, nil)
					}
				}
				v.paste, v.pasting, v.invalidPaste = nil, k.Start(), false
			case *tcell.EventKey:
				if v.pasting {
					v.pasteKey(k)
				} else if v.key(ctx, k) {
					return nil
				}
			}
		}
	}
}
func (v *treeView) pasteKey(k *tcell.EventKey) {
	if v.editor == nil {
		return
	}
	r := k.Rune()
	switch {
	case len(v.paste) >= direct.TaskLimit:
		v.invalidPaste = true
		return
	case k.Key() == tcell.KeyEnter || k.Key() == tcell.KeyCtrlJ:
		r = '\n'
	case k.Key() == tcell.KeyTab:
		r = '\t'
	case k.Key() != tcell.KeyRune || !unicode.IsPrint(r):
		v.invalidPaste = true
		return
	}
	v.paste = append(v.paste, r)
}
func (v *treeView) move(i int) {
	v.cursor = max(0, min(i, len(v.rows)-1))
	v.scroll, v.artifact = 0, 0
	v.detail = ""
}
func (v *treeView) navigate(key string) bool {
	id := v.selected()
	if id == "" {
		return false
	}
	n := v.tree.Node(id)
	switch key {
	case "Backspace", "Backspace2":
		v.returnToOrigin()
	case "Down", "j":
		v.move(v.cursor + 1)
	case "Up", "k":
		v.move(v.cursor - 1)
	case "Left", "h":
		if v.link() != "" {
			v.show(v.tree, id)
		} else if v.rows[v.cursor].branch && !v.folded[id] {
			v.folded[id] = true
			v.show(v.tree, id)
		} else if n.Parent != "" {
			v.show(v.tree, n.Parent)
		}
	case "Right", "l":
		if v.jump() {
			return true
		}
		if v.folded[id] {
			delete(v.folded, id)
			v.show(v.tree, id)
		} else if v.rows[v.cursor].branch {
			v.move(v.cursor + 1)
		}
	default:
		return false
	}
	return true
}
func (v *treeView) launch(fresh bool) {
	v.fresh = fresh
	v.mode = "launch"
}

func (v *treeView) openSelected() {
	v.notice = ""
	if v.jump() {
		return
	}
	n := v.tree.Node(v.selected())
	if n.ID == "" {
		return
	}
	if n.Closed {
		v.notice = "Closed · c reopen"
		return
	}
	if v.store != nil {
		v.workers = v.store.Workers(v.tree)
	}
	if w, held := v.workers[n.Root()]; held {
		if w.ID == n.ID && v.store != nil && v.window.follow(v.store, v.tree, n.ID) {
			return
		}
		v.notice = v.workerHint(n)
		return
	}
	v.mode = "work"
}

func (v *treeView) mouse(s tcell.Screen, k *tcell.EventMouse) {
	x, y := k.Position()
	w, h := s.Size()
	if w < 38 || h < 12 {
		return
	}
	width, rows := treeSize(w, h)
	switch k.Buttons() {
	case tcell.WheelDown:
		v.move(v.cursor + 1)
	case tcell.WheelUp:
		v.move(v.cursor - 1)
	case tcell.Button1:
		if y == 0 && x < width && v.origin.ID != "" {
			v.returnToOrigin()
			return
		}
		if x < width && y >= 2 && y < 2+rows && y-2+v.top < len(v.rows) {
			if v.clickRow(y-2+v.top, x-2, width-3) {
				v.openSelected()
			}
		}
	}
}
func (v *treeView) write(mode, text string) {
	v.mode = mode
	v.editor = tview.NewTextArea().SetMaxLength(direct.TaskLimit).SetTextStyle(tcell.StyleDefault).SetText(text, true)
	v.editor.SetBackgroundColor(tcell.ColorDefault)
	v.editor.Focus(nil)
}
func (v *treeView) apply(ctx context.Context, action, text string) {
	id := v.selected()
	var err error
	switch action {
	case "new", "blank":
		id, err = v.store.NewRoot(ctx, text, action == "blank")
	case "clean", "carry":
		id, err = v.store.Promote(ctx, v.tree, id, action == "carry")
	case "refresh":
	default:
		id, err = v.store.Edit(v.tree, id, action, text)
	}
	if err != nil {
		v.notice = err.Error()
		return
	}
	t, err := v.store.Load()
	if err != nil {
		v.notice = err.Error()
		v.mode, v.editor = "", nil
		return
	}
	v.mode, v.editor = "", nil
	v.show(t, id)
	v.workers = v.store.Workers(t)
	switch action {
	case "clean", "carry":
		v.notice = "Detached · task folder moved · original code untouched"
	case "keep":
		v.notice = "Closed · Edda note kept here, not published"
	case "nothing":
		v.notice = "Closed · workspace and children kept"
	}
}
func (v *treeView) key(ctx context.Context, k *tcell.EventKey) bool {
	v.notice = ""
	id := v.selected()
	n := v.tree.Node(id)
	key := k.Name()
	if k.Key() == tcell.KeyRune {
		key = string(k.Rune())
	}
	if k.Key() == tcell.KeyEscape || k.Key() == tcell.KeyCtrlC {
		if v.mode == "" {
			return true
		}
		v.mode, v.editor = "", nil
		return false
	}
	if v.editor != nil {
		switch k.Key() {
		case tcell.KeyEnter:
			v.apply(ctx, v.mode, v.editor.GetText())
		case tcell.KeyCtrlJ:
			v.editor.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, 0), nil)
		case tcell.KeyCtrlT:
			if v.mode != "keep" && v.editor.GetTextLength()+len(direct.TaskHeadings)+2 <= direct.TaskLimit {
				text := v.editor.GetText()
				if text != "" {
					text += "\n\n"
				}
				v.editor.SetText(text+direct.TaskHeadings, false)
			}
		default:
			v.editor.InputHandler()(k, nil)
		}
		return false
	}
	switch v.mode {
	case "close":
		if key == "n" {
			v.apply(ctx, "nothing", "")
		} else if key == "k" {
			v.write("keep", "")
		}
	case "promote":
		if key == "h" {
			v.apply(ctx, "clean", "")
		} else if key == "w" {
			v.apply(ctx, "carry", "")
		}
	case "work":
		if key == "y" || key == "f" {
			v.launch(key == "f")
			return true
		}
	case "":
		if key == "+" || key == "Enter" && id == "" {
			v.mode = "new-chat"
			return true
		}
		if v.navigate(key) {
			return false
		}
		if v.link() != "" {
			switch key {
			case "Enter":
				v.jump()
				return false
			case "q", "n", "b", "PgUp", "PgDn", "r":
			default:
				v.notice = "Shortcut · Enter to go to the task"
				return false
			}
		}
		switch key {
		case "q":
			return true
		case "r":
			v.apply(ctx, "refresh", "")
			if v.tree.Unavailable > 0 {
				v.notice = fmt.Sprintf("%d workspace(s) need repair · w location", v.tree.Unavailable)
			}
		case "w":
			if v.detail != "" {
				v.detail = ""
			} else {
				v.detail = v.store.Location(n)
			}
			v.scroll, v.artifact = 0, 0
		case "m":
			if id == "" {
				return false
			}
			text, next, err := v.store.Document(n, v.artifact)
			if err != nil {
				v.notice = err.Error()
				return false
			}
			v.scroll, v.detail, v.artifact = 0, text, next
		case "n":
			v.write("new", "")
		case "b":
			v.write("blank", "")
		case "PgDn":
			v.scroll += max(1, v.page-1)
		case "PgUp":
			v.scroll = max(0, v.scroll-max(1, v.page-1))
		default:
			if id == "" {
				return false
			}
			switch key {
			case "a":
				v.write("child", "")
			case "e":
				v.write("edit", n.Text)
			case "p":
				if n.Parent != "" {
					v.mode = "promote"
				} else {
					v.notice = "Already a root task"
				}
			case "c":
				if n.Closed {
					v.apply(ctx, "reopen", "")
				} else {
					v.mode = "close"
				}
			case "Enter":
				v.openSelected()
			}
		}
	}
	return false
}

// Keep the same tree width as the task chat on a wide terminal. Stack the same selection and note on
// small screens; never substitute chat IDs for task text.
func treeSize(w, h int) (int, int) {
	if w >= threeColumns {
		return treeColumns(w), h - 6
	}
	if w >= 82 {
		return min(w*2/5, 52), h - 6
	}
	return w, max(2, (h-7)*2/5)
}
func (v *treeView) draw(s tcell.Screen) {
	s.Clear()
	s.HideCursor()
	defer s.Show()
	w, h := s.Size()
	body := tcell.StyleDefault
	quiet := body.Dim(true)
	accent := body.Bold(true).Foreground(tcell.ColorLightSkyBlue)
	put := func(y int, style tcell.Style, text string) { line(s, 1, y, w-2, style, text) }
	if w < 38 || h < 12 {
		line(s, 0, 0, w, body, "Resize to 38 × 12 or larger")
		return
	}
	id := v.selected()
	n := v.tree.Node(id)
	if v.mode == "" && id == "" {
		put(0, accent, "Tasks")
	}
	if v.editor != nil {
		title := map[string]string{"new": "New root · copy committed HEAD", "blank": "New root · blank workspace", "edit": "Edit task", "child": "New subtask · shared workspace", "keep": "For Edda · private note only"}[v.mode]
		put(0, accent, title)
		if v.mode == "child" {
			put(1, quiet, "Under: "+n.Label())
		}
		if v.mode == "new" {
			put(1, quiet, "Uncommitted files stay where they are.")
		}
		if v.mode == "keep" {
			put(1, quiet, "Keep a lesson or pointer · no publishing")
		}
		v.editor.SetRect(2, 3, w-4, h-6)
		v.editor.Draw(s)
		if v.mode != "keep" {
			put(h-3, quiet, "Ctrl-T add optional Desk headings")
		}
		put(h-1, body, "Enter save · ^J newline · Esc cancel")
		if v.notice != "" {
			put(h-2, accent, v.notice)
		}
		return
	}
	if v.mode != "" {
		title, text, keys := "", "", ""
		switch v.mode {
		case "close":
			title = "What should survive this task?"
			text = "Consider Edda: a decision, lesson or pointer to evidence. Keep a Markdown note or choose nothing new. No publishing. Children and files stay put."
			keys = "k keep note · n nothing new · Esc"
		case "promote":
			title = "Detach this task and its children?"
			text = "Move this task folder to a new workspace. No old chat or parent notes.\nh  Committed HEAD only\nw  Include uncommitted changes and new nonignored files, even siblings’ edits."
			keys = "h clean · w with edits · Esc cancel"
		case "work":
			title = "Open Live Bash for this task?"
			text = "Bash runs as you: files and network. Sending can cost money and shares task, ancestors, child labels, decision requests and prior changes. No automatic turn. /tasks returns. /goldfish for fresh review."
			if n.ChatOnly {
				title = "Open chat only for this task?"
				text = "No Bash or automatic file context. No automatic turn. /tasks returns."
			}
			if n.Folder {
				text = "Original folder · not isolated. " + text
			}
			keys = "y open · f fresh chat · Esc cancel"
		}
		put(0, accent, title)
		put(1, body, n.Label())
		for i, s := range wrapCenter(text, w-2) {
			if i+3 >= h-2 {
				break
			}
			put(i+3, body, s)
		}
		put(h-2, accent, v.notice)
		put(h-1, body, keys)
		return
	}
	if id == "" && v.detail != "" {
		for i, part := range wrapCenter(v.detail, w-2) {
			if i < h-3 {
				put(1+i, body, part)
			}
		}
		put(h-1, quiet, "w back")
		return
	}
	if id == "" {
		put(3, body, "What are you working on?")
		put(5, accent, "n  Start from Git HEAD")
		put(6, accent, "b  Start blank")
		put(7, quiet, "Children share it until detached.")
		put(8, quiet, "Enter  New conversation")
		put(h-1, body, "n Git · b blank · r refresh · q quit")
		put(h-3, accent, v.notice)
		return
	}
	if v.link() != "" {
		n = v.preview()
	}
	tw, rows := treeSize(w, h)
	v.drawOutline(s, tw, rows, 0, true, "", accent)
	x, y, width := tw+2, 2, w-tw-3
	root := v.tree.Node(n.Root())
	if tw == w {
		x, y, width = 1, 4+rows, w-2
	} else {
		for i := 0; i < h-3; i++ {
			line(s, tw, i, 1, quiet, "│")
		}
	}
	if w >= threeColumns {
		available := width - 3
		panel := max(34, (available+3)*2/5)
		width = available - panel
		right := x + width + 3
		for i := 0; i < h-3; i++ {
			line(s, right-2, i, 1, quiet, "│")
		}
		line(s, x, 0, width, quiet, "Task · preview only")
		line(s, right, 0, panel, accent, "Agent")
		line(s, right, 1, panel, body, v.workerLabel(n))
		hint := "Enter or click to open this task’s chat. Nothing is sent until you write."
		if worker, held := v.workers[n.Root()]; held {
			hint = v.workerHint(n)
			if worker.ID == n.ID && v.window.owns(worker) {
				hint = "Enter or click to return to the live chat."
			}
		} else if n.Closed {
			hint = "Closed · c to reopen"
		}
		if v.link() != "" {
			hint = "Shortcut · Enter to reveal this task in its own tree. No chat opens."
		}
		for i, part := range wrapCenter(hint, panel) {
			if i+3 < h-3 {
				line(s, right, i+3, panel, quiet, part)
			}
		}
	} else {
		line(s, 2, 1, tw-3, quiet, v.workerLabel(n))
	}
	if n.ID == "" {
		line(s, x, y, width, accent, "Linked task unavailable")
		put(h-1, quiet, "← source · r reload · q quit")
		return
	}
	state := ""
	if n.Closed {
		state = "Closed · "
	}
	line(s, x, y-1, width, accent, state+"Workspace · "+root.Label())
	text := n.Text
	if v.detail != "" {
		text = v.detail
	}
	lines := wrapCenter(strings.ReplaceAll(text, "\t", "    "), width)
	v.page = max(1, h-3-y)
	v.scroll = min(v.scroll, max(0, len(lines)-v.page))
	for i := v.scroll; i < min(len(lines), v.scroll+v.page); i++ {
		line(s, x, y+i-v.scroll, width, body, lines[i])
	}
	if v.notice != "" {
		put(h-3, accent, v.notice)
	} else if len(lines) > v.page {
		put(h-3, quiet, fmt.Sprintf("PgUp/Dn %d–%d/%d · m docs · w path", v.scroll+1, min(len(lines), v.scroll+v.page), len(lines)))
	} else {
		put(h-3, quiet, "m Markdown · w workspace path")
	}
	if v.link() != "" {
		put(h-2, body, "↗ Shortcut · separate task tree")
		put(h-1, quiet, "Enter reveal · ← source · q quit")
		return
	}
	closeLabel := "close"
	if n.Closed {
		closeLabel = "reopen"
	}
	if w < 62 {
		put(h-2, body, "+ new  n Git b blank a child e edit p split")
		put(h-1, body, "Enter work · c "+closeLabel+" · r reload · q")
	} else {
		put(h-2, body, "+ new chat   n Git   b blank   a child   e edit   p detach   c "+closeLabel)
		put(h-1, quiet, "↑↓ select   ←→ fold   Enter work   r refresh   q quit")
	}
}
