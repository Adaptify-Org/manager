// A tree is a disposable view of the work itself. The project directory
// selects a private workspace collection; it does not select a chat or Actor.
package direct

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"manager/internal/project"
	"manager/internal/shell"
)

// A writing aid, not a schema. Only the entry point is read automatically.
const TaskHeadings = "# Vision\n\n# Current understanding\n\n# Current focus\n\n# Open questions\n\n# Working notes\n"
const taskEntry = "TASK.md"
const taskDir = ".work"

// A node's relative directory, not its title or position, is its stable
// handle. Arbitrary Markdown, tests and other files can live alongside it.
type TaskNode struct {
	ID, Parent, Text string
	Closed           bool
	Folder           bool // original folder work, never a path supplied by the task
	ChatOnly         bool // display and review; read again under the workspace lock
	Children         []string
	Decision         string // first open request for the immediate parent
	Waiting          int    // total unresolved requests on this branch, even when folded
	launch           taskLaunch
	identity         string // OS directory identity, never taken from editable text
}

func (n TaskNode) Label() string {
	for _, line := range strings.Split(n.Text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.Contains("\n"+TaskHeadings, "\n"+line+"\n") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
	}
	return "Untitled task"
}

// A worker can leave one actionable request in ordinary text. No event
// history or notification queue: edit the line to resolve or replace it.
func decisionLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if value, ok := strings.CutPrefix(line, "Needs decision:"); ok {
			if question := strings.TrimSpace(value); question != "" {
				return question
			}
		}
	}
	return ""
}

func (n TaskNode) Root() string { k, _, _ := strings.Cut(n.ID, "/"); return k }
func (n TaskNode) Directory() string {
	_, path, _ := strings.Cut(n.ID, "/")
	return filepath.Join(taskDir, path)
}

// RelatedID recognizes canonical Markdown destinations into another root
// of this collection. It only constructs a lookup key, never a pathname to
// open. A child is two directories deeper for each tasks/<slug> pair.
func (n TaskNode) RelatedID(destination string) string {
	rest, ok := strings.CutPrefix(destination, strings.Repeat("../", strings.Count(n.ID, "/")+2))
	if !ok {
		return ""
	}
	key, rest, ok := strings.Cut(rest, "/"+taskDir+"/")
	if !ok || !spaceKey.MatchString(key) || key == n.Root() {
		return ""
	}
	for rest != taskEntry {
		child, ok := strings.CutPrefix(rest, "tasks/")
		if !ok {
			return ""
		}
		slug, next, ok := strings.Cut(child, "/")
		if !ok || !taskName.MatchString(slug) {
			return ""
		}
		key += "/tasks/" + slug
		rest = next
	}
	return key
}

type TaskTree struct {
	Roots       []string
	Nodes       map[string]*TaskNode
	bytes       int
	Unavailable int // unreadable workspaces are never treated as empty writable roots
}

func (t TaskTree) Node(id string) TaskNode {
	if n := t.Nodes[id]; n != nil {
		return *n
	}
	return TaskNode{}
}

// A late keypress cannot switch to different work merely because the list
// order changed. Review the selected subtree and the context it inherits.
func (t TaskTree) Stamp(id string) string {
	h := sha256.New()
	for p := t.Node(id).Parent; p != ""; p = t.Node(p).Parent {
		fmt.Fprintf(h, "%s\x00%s\x00", p, t.Node(p).Text)
	}
	var walk func(string)
	walk = func(id string) {
		n := t.Node(id)
		fmt.Fprintf(h, "%s\x00%s\x00%t\x00%t\x00%t\x00%s\x00", n.ID, n.identity, n.Closed, n.ChatOnly, n.Folder, n.Text)
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00", n.launch.Protocol, n.launch.Model, n.launch.Original)
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(id)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// FindStamp resolves exactly the subtree the user reviewed. In particular,
// never fall back to a neighboring row after a rename, deletion or refresh.
func (t TaskTree) FindStamp(stamp string) string {
	if len(stamp) != sha256.Size*2 {
		return ""
	}
	for key := range t.Nodes {
		if t.Stamp(key) == stamp {
			return key
		}
	}
	return ""
}

func (n TaskNode) SameEntry(other TaskNode) bool {
	return n.ID != "" && n.ID == other.ID && n.identity == other.identity
}

type TreeStore struct{ dir, source string }

func OpenTree() (*TreeStore, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	src, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, err
	}
	dir, err := stateDir("workspaces", "")
	if err != nil {
		return nil, err
	}
	return &TreeStore{dir, src}, nil
}

var spaceKey = regexp.MustCompile(`^[A-Z2-7]{26}$`)
var taskName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
var errTreeChanged = errors.New("task changed · refresh before editing")
var errTaskText = errors.New("write some task text · plain text up to 16 KiB")
var errTreeLimit = errors.New("workspace exceeds task navigation limits")

func validEntry(text string) bool {
	return validText(text) && strings.TrimSpace(text) != strings.TrimSpace(TaskHeadings)
}
func (s *TreeStore) Workspace(n TaskNode) string {
	if !spaceKey.MatchString(n.Root()) {
		return ""
	}
	return filepath.Join(s.dir, n.Root())
}
func (s *TreeStore) Load() (TaskTree, error) {
	if err := project.CheckHome(s.dir); err != nil {
		return TaskTree{}, err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return TaskTree{}, err
	}
	tree := TaskTree{Nodes: map[string]*TaskNode{}}
	for _, e := range entries {
		if !spaceKey.MatchString(e.Name()) {
			continue
		}
		part := TaskTree{Nodes: map[string]*TaskNode{}}
		if !e.IsDir() || s.readSpace(&part, e.Name()) != nil {
			tree.Unavailable++
			continue
		}
		if len(tree.Nodes)+len(part.Nodes) > 4096 || tree.bytes+part.bytes > boardLimit {
			return TaskTree{}, errTreeLimit
		}
		tree.bytes += part.bytes
		tree.Roots = append(tree.Roots, e.Name())
		for key, node := range part.Nodes {
			tree.Nodes[key] = node
		}
	}
	return tree, nil
}
func (s *TreeStore) readSpace(tree *TaskTree, key string) error {
	if !spaceKey.MatchString(key) {
		return errSpace
	}
	dir := filepath.Join(s.dir, key)
	if err := checkSpace(dir); err != nil {
		return err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	if err = tree.read(r, key, "", 0); err != nil {
		return err
	}
	for id, n := range tree.Nodes {
		l := TaskLease{id: id, store: s, identity: n.identity}
		p, err := l.readLaunch()
		if err != nil {
			return err
		}
		n.launch = p
		n.ChatOnly = p.ChatOnly
		n.Folder = p.Original != ""
		if n.Folder && n.ID != key {
			return errSpace
		}
	}
	if tree.Node(key).Folder {
		for _, n := range tree.Nodes {
			n.Folder = true
		}
	}
	return nil
}

// Descend only through explicitly named task directories. Never walk the
// repository, interpret links in the brief, or follow a directory symlink.
func (t *TaskTree) read(r *os.Root, id, parent string, depth int) error {
	if depth > 64 || len(t.Nodes) >= 4096 {
		return errTreeLimit
	}
	n := &TaskNode{ID: id, Parent: parent}
	dir := n.Directory()
	info, err := r.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errSpace
	}
	stat := info.Sys().(*syscall.Stat_t)
	n.identity = fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	b, err := inputFile(r, filepath.Join(dir, taskEntry), TaskLimit)
	if err != nil {
		return fmt.Errorf("cannot read %s/%s: %w", dir, taskEntry, err)
	}
	n.Text = string(b)
	if !validEntry(n.Text) {
		return fmt.Errorf("%s: %w", dir, errTaskText)
	}
	t.bytes += len(b)
	if t.bytes > boardLimit {
		return errTreeLimit
	}
	st, err := r.Lstat(filepath.Join(dir, ".closed"))
	if err == nil {
		if !st.Mode().IsRegular() {
			return errSpace
		}
		n.Closed = true
	} else if !os.IsNotExist(err) {
		return err
	}
	if !n.Closed {
		n.Decision = decisionLine(n.Text)
		if n.Decision != "" {
			n.Waiting = 1
		}
	}
	t.Nodes[id] = n
	sub := filepath.Join(dir, "tasks")
	st, err = r.Lstat(sub)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !st.IsDir() {
		return errSpace
	}
	f, err := r.Open(sub)
	if err != nil {
		return err
	}
	defer f.Close()
	entries, err := f.ReadDir(4097)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) > 4096 {
		return errTreeLimit
	}
	for _, e := range entries {
		if !e.IsDir() || !taskName.MatchString(e.Name()) {
			continue
		}
		child := filepath.Join(sub, e.Name(), taskEntry)
		if _, err := r.Lstat(child); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		n.Children = append(n.Children, id+"/tasks/"+e.Name())
	}
	slices.Sort(n.Children)
	for _, child := range n.Children {
		if err = t.read(r, child, id, depth+1); err != nil {
			return err
		}
		n.Waiting += t.Node(child).Waiting
	}
	return nil
}

// Lock the root, never the participant. Re-read only that workspace under
// the lock. Other roots can continue to change in other terminals.
type TaskLease struct {
	launch               taskLaunch
	folder               bool
	atSource             bool // root or child sharing the original checkout
	standalone           bool
	store                *TreeStore
	file                 *os.File
	id, dir              string
	identity             string
	work                 taskHandoff
	worker               *os.File
	model, window, focus string
}

func (l *TaskLease) workspace() string {
	if l.atSource {
		return l.store.source
	}
	return l.dir
}
func (l *TaskLease) Close() { l.clearWorker(); l.file.Close() }
func (l *TaskLease) current() (TaskTree, error) {
	if _, err := l.file.Stat(); err != nil {
		return TaskTree{}, err
	}
	t := TaskTree{Nodes: map[string]*TaskNode{}}
	if err := l.store.readSpace(&t, filepath.Base(l.dir)); err != nil {
		return TaskTree{}, err
	}
	if n := t.Node(l.id); n.ID == "" || l.identity != "" && l.identity != n.identity {
		return TaskTree{}, errTreeChanged
	}
	return t, nil
}
func (s *TreeStore) acquire(id, stamp string) (*TaskLease, error) {
	key, _, _ := strings.Cut(id, "/")
	if !spaceKey.MatchString(key) {
		return nil, errSpace
	}
	dir := filepath.Join(s.dir, key)
	lock, err := shell.LockWorkspace(dir)
	if err != nil {
		return nil, err
	}
	l := &TaskLease{store: s, file: lock, id: id, dir: dir}
	tree, err := l.current()
	if err != nil || tree.Stamp(id) != stamp {
		l.Close()
		if err != nil {
			return nil, err
		}
		return nil, errTreeChanged
	}
	l.identity = tree.Node(id).identity
	l.atSource = tree.Node(id).Folder
	l.folder = tree.Node(id).launch.Original != ""
	l.launch = tree.Node(id).launch
	return l, nil
}
func (s *TreeStore) Work(id, stamp string) (*TaskLease, error) {
	l, err := s.acquire(id, stamp)
	if err != nil {
		return nil, err
	}
	t, err := l.current()
	if err != nil || t.Node(id).Closed {
		l.Close()
		return nil, errors.New("reopen the task to work on it")
	}
	return l, nil
}

// Publish a complete new directory by rename, never overwrite a namesake.
func addChild(dir, text string) (string, error) {
	if !validEntry(text) {
		return "", errTaskText
	}
	base := filepath.Join(dir, "tasks")
	if err := os.Mkdir(base, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if st, err := os.Lstat(base); err != nil || !st.IsDir() {
		return "", errSpace
	}
	temp, err := os.MkdirTemp(base, ".adding-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	if err = os.WriteFile(filepath.Join(temp, taskEntry), []byte(text), 0600); err != nil {
		return "", err
	}
	label := strings.ToLower((TaskNode{Text: text}).Label())
	parts := strings.FieldsFunc(label, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	name := strings.Join(parts, "-")
	if name == "" {
		name = "task"
	}
	name = name[:min(len(name), 44)]
	for i := 1; i <= 4096; i++ {
		next := name
		if i > 1 {
			next = fmt.Sprintf("%s-%d", name, i)
		}
		path := filepath.Join(base, next)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			if err != nil {
				return "", err
			}
			continue
		}
		if err = os.Rename(temp, path); err != nil {
			return "", err
		}
		return next, nil
	}
	return "", errTreeLimit
}

// Markdown stays in the work, including any optional takeaway. A close
// neither publishes to Edda nor closes descendants or removes the checkout.
func (s *TreeStore) Edit(t TaskTree, id, action, text string) (string, error) {
	l, err := s.acquire(id, t.Stamp(id))
	if err != nil {
		return "", err
	}
	defer l.Close()
	n := t.Node(id)
	dir := filepath.Join(l.dir, n.Directory())
	closed := filepath.Join(dir, ".closed")
	switch action {
	case "child":
		if len(t.Nodes) >= 4096 || t.bytes+len(text) > boardLimit || strings.Count(id, "/") >= 128 {
			return "", errTreeLimit
		}
		name, err := addChild(dir, text)
		return id + "/tasks/" + name, err
	case "edit":
		if !validEntry(text) {
			return "", errTaskText
		}
		if t.bytes+len(text)-len(n.Text) > boardLimit {
			return "", errTreeLimit
		}
		return id, writeState(dir, taskEntry, []byte(text))
	case "reopen":
		return id, os.Remove(closed)
	case "keep", "nothing":
		if action == "keep" {
			if !validText(text) {
				return "", errTaskText
			}
			if err = saveArtifact(dir, "takeaway", text); err != nil {
				return "", err
			}
		}
		f, err := os.OpenFile(closed, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		return id, errors.Join(f.Close(), l.clearHandoff())
	default:
		return "", errors.New("unknown task edit")
	}
}
func saveArtifact(dir, kind, text string) error {
	f, err := os.CreateTemp(dir, kind+"-*.md")
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Only the selected branch moves. The new checkout is built off to the
// side; the old work directory is still intact if any preparation fails.
func (s *TreeStore) NewRoot(ctx context.Context, text string, blank bool) (string, error) {
	if !validEntry(text) {
		return "", errTaskText
	}
	src := s.source
	if blank {
		src = ""
	}
	return s.create(ctx, src, false, false, func(path string) error {
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, taskEntry), []byte(text), 0600)
	})
}
func (s *TreeStore) Promote(ctx context.Context, t TaskTree, id string, carry bool) (string, error) {
	n := t.Node(id)
	if n.Parent == "" {
		return "", errors.New("select a subtask to detach")
	}
	l, err := s.acquire(id, t.Stamp(id))
	if err != nil {
		return "", err
	}
	defer l.Close()
	if l.atSource && carry {
		return "", errors.New("original folder edits are not part of this private workspace · use clean")
	}
	return s.create(ctx, l.dir, true, carry, func(path string) error {
		current, err := l.current()
		if err != nil || current.Stamp(id) != t.Stamp(id) {
			return errTreeChanged
		}
		return os.Rename(filepath.Join(l.dir, n.Directory()), path)
	})
}
func (s *TreeStore) create(ctx context.Context, src string, managed, carry bool, install func(string) error) (string, error) {
	key := rand.Text()[:26]
	dst := filepath.Join(s.dir, key)
	stage, err := os.MkdirTemp(s.dir, ".building-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	tmp := filepath.Join(stage, key)
	if err = copySpace(ctx, src, tmp, managed, carry); err != nil {
		return "", err
	}
	// This lock covers only publishing completed roots, not work. Two new
	// conversations in different workspaces must not fail each other at launch.
	publish := filepath.Join(s.dir, "publish")
	lock, err := shell.LockWorkspace(publish)
	for i := 0; shell.WorkspaceBusy(err) && i < 100; i++ {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
		lock, err = shell.LockWorkspace(publish)
	}
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if _, err = os.Lstat(dst); !os.IsNotExist(err) {
		return "", errSpace
	}
	if err = os.Rename(tmp, dst); err != nil {
		return "", err
	}
	if err = install(filepath.Join(dst, taskDir)); err != nil {
		os.RemoveAll(dst)
		return "", err
	}
	return key, nil
}

// Location is shown only on demand. A long storage path isn't a task label.
func (s *TreeStore) Location(n TaskNode) string {
	if n.Folder {
		return "Original folder · not isolated\n" + s.source + "\n\nTask\n" + filepath.Join(s.Workspace(n), n.Directory(), taskEntry)
	}
	if n.ID == "" {
		return "Workspace collection\n" + s.dir
	}
	return "Workspace\n" + s.Workspace(n) + "\n\nTask\n" + filepath.Join(n.Directory(), taskEntry)
}

// Cycle through nearby Markdown without adding it to a model request. Do
// not open arbitrary references found inside a document or traverse links.
func (s *TreeStore) Document(n TaskNode, index int) (string, int, error) {
	dir := s.Workspace(n)
	if err := checkSpace(dir); err != nil {
		return "", 0, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	if _, err = inputFile(root, filepath.Join(n.Directory(), taskEntry), TaskLimit); err != nil {
		return "", 0, err
	}
	area, err := root.Open(n.Directory())
	if err != nil {
		return "", 0, err
	}
	defer area.Close()
	entries, err := area.ReadDir(513)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", 0, err
	}
	if len(entries) > 512 {
		return "", 0, errTreeLimit
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, ".") && name != taskEntry && strings.HasSuffix(name, ".md") && entry.Type().IsRegular() {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", 0, errors.New("only TASK.md here")
	}
	if index >= len(names) {
		return "", 0, nil
	}
	slices.Sort(names)
	name := names[index]
	b, err := inputFile(root, filepath.Join(n.Directory(), name), 64<<10)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%s · %d/%d\n\n%s", display(name), index+1, len(names), display(string(b))), index + 1, nil
}
