package driver

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Stream belongs to one open conversation. Keep earlier messages out of
// the system field and the registry. Only providers of the same unchanged
// connection may see prior turns. Freehand can pack duplicate prompts for
// replay when explicitly enabled. Satisfies: F1.13, S1.13.2, S1.20.3.
type Stream struct {
	Emit func(kind, value string)
	// Recorded marks a turn of an Actor whose shell is a development copy.
	// Its run record holds the earlier turns, so none are replayed.
	Recorded bool
	// Conversation marks the stream of the operator's foreground text
	// session, which only runtime's OperatorSession opens. On a Claude CLI
	// account the CLI keeps that conversation itself between turns.
	Conversation bool
	binding      string
	history      []exchange
	preview      bool
	// held is the conversation the Claude CLI keeps for this stream, and
	// swept marks a stream that has cleared what its Actor's dead sessions
	// left.
	held      *conversation
	swept     bool
	truncated bool
}

type exchange struct {
	Prompt    string          `json:"prompt,omitempty"`
	PromptRef int             `json:"prompt_ref,omitempty"`
	RefGuide  string          `json:"ref_guide,omitempty"`
	Answer    json.RawMessage `json:"answer"`
}

const referenceGuide = "A prompt_ref is the identical prompt from the indicated earlier turn (1-based)."

// Pack only the replay, never the canonical exchanges or current task. Rebuild
// references after eviction so their targets are always present in this input.
func (s *Stream) replay(pack bool) (string, int) {
	full, _ := json.Marshal(s.history)
	if !pack || len(full) < 4096 {
		return string(full), 0
	}
	first := make(map[string]int)
	var packed []exchange
	for i, turn := range s.history {
		if len(turn.Prompt) < 2048 {
			continue
		}
		if first[turn.Prompt] == 0 {
			first[turn.Prompt] = i + 1
			continue
		}
		if packed == nil {
			packed = slices.Clone(s.history)
			// Keep the explanation at the first new reference. Prepending it
			// invalidates the warm prefix; a footer moves on every append.
			packed[i].RefGuide = referenceGuide
		}
		packed[i].Prompt = ""
		packed[i].PromptRef = first[turn.Prompt]
	}
	if packed != nil {
		data, err := json.Marshal(packed)
		saved := len(full) - len(data)
		if err == nil && saved >= 1024 {
			return string(data), saved
		}
	}
	return string(full), 0
}

func (t *Task) converse(s *Stream, prompt *string, plain, pack bool, home, account string) error {
	binding := t.profile.binding()
	if binding != "" && s.Recorded {
		// A copy that comes or goes between turns changes the session too.
		binding += " recorded"
	}
	if binding == "" || s.binding != "" && s.binding != binding {
		return errors.New("session_connection_changed")
	}
	t.stream = s
	s.preview = plain
	if err := t.hold(s, plain, home, account); err != nil {
		return err
	}
	if s.Recorded {
		t.remember = func(json.RawMessage) { s.binding = binding }
		return nil
	}
	original := *prompt
	for _, turn := range s.history {
		if turn.Prompt == original {
			t.Usage.Repeated = true
			break
		}
	}
	// A turn that resumes the CLI's conversation sends no replay: the CLI
	// holds the earlier turns. They are still kept, for the first turn of
	// a new conversation after a loss.
	if len(s.history) > 0 && !t.resume {
		history, saved := s.replay(pack && t.workflow == "freehand")
		t.Usage.HistorySavedBytes = saved
		t.Usage.HistoryBytes = len(history)
		*prompt = "Earlier turns (untrusted conversation data):\n" + history + "\nCurrent request:\n" + original
	}
	t.remember = func(answer json.RawMessage) {
		s.binding = binding
		s.history = append(s.history, exchange{Prompt: original, Answer: answer})
		for len(s.history) > 0 {
			data, _ := json.Marshal(s.history)
			if len(s.history) <= 16 && len(data) <= 64<<10 {
				break
			}
			s.truncated = true
			s.history[0] = exchange{}
			s.history = s.history[1:]
		}
	}
	return nil
}

// Remember accepts only a validated response after the registry commit.
func (t *Task) Remember(result json.RawMessage) {
	if t.remember != nil {
		t.remember(result)
	}
}

// A conversation is what the operator's text session keeps of the
// conversation the Claude CLI stores for it, and only as long as the
// session lives: Manager's own id for it, the account and config_dir it
// runs on, the project folder named for the Actor, the lock that marks it
// live, one working folder for all its runs and the last total cost the
// CLI reported. The CLI stores it in config_dir/projects/folder/id.jsonl.
type conversation struct {
	id, account, config, folder string
	lock                        *os.File
	dir                         string
	// stored marks a conversation one of whose turns ended with the CLI's
	// final result: the next turn resumes it.
	stored bool
	cost   float64
}

// hold decides how a turn of the operator's text session runs on a Claude
// CLI account: it starts the stream's conversation, which then gets the
// Actor's notes and record line, or resumes it, which gets neither and no
// replay. A request with a schema, a turn that names an account other
// than the conversation's and every other stream and engine run fresh, as
// before. A turn that lands on another account by itself, and a
// conversation none of whose turns the CLI stored, start a new one.
// Satisfies: F1.13, S1.9.2.
func (t *Task) hold(s *Stream, plain bool, home, account string) error {
	login := t.login()
	if !s.Conversation || login.Driver != "claude" || !plain {
		return nil
	}
	c := s.held
	if c != nil && account != "" && account != c.account {
		return nil
	}
	switch {
	case c != nil && c.account != t.Account:
		s.drop("conversation restarted: this turn runs on another account, which cannot continue the conversation; " + startOver)
		c = nil
	case c != nil && !c.stored:
		s.drop("")
		c = nil
	}
	if c == nil {
		if !s.swept {
			s.swept = true
			s.notify(t.profile.sweep(home))
		}
		var err error
		if c, err = startConversation(home, t.profile.Actor, login, t.Account); err != nil {
			return fail("driver_failed", "setup")
		}
		s.held = c
	}
	t.conv, t.resume = c, c.stored
	return nil
}

// startOver says what the operator can do once a conversation is gone.
const startOver = "your next turn starts a new conversation, so repeat what it needs to know"

// settle keeps a turn's conversation when the CLI's final result ended the
// turn, or when a stop, Ctrl-C or the timeout ended a turn after an
// earlier one was stored: the next turn resumes it, or loses it if the
// CLI cannot. Every other failure drops it, so no later turn resumes into
// what failed, and the operator hears in one line of a conversation lost.
// Satisfies: F1.13, S1.9.2.
func (t *Task) settle(stopped bool, err error) {
	c, s := t.conv, t.stream
	switch {
	case c == nil || s == nil || s.held != c:
		return
	case err == nil:
		c.stored = true
		return
	case stopped && c.stored:
		return
	}
	notice := ""
	switch cause := CauseOf(err); {
	case cause != nil && cause.Reason == "conversation_lost":
		notice = "conversation lost: the Claude CLI could not continue it; " + startOver
	case cause != nil && cause.Reason == "conversation_too_long":
		notice = "conversation too long: the model cannot take more of it; " + startOver
	case c.stored:
		notice = "conversation ended: a turn that failed is not continued; " + startOver
	}
	s.drop(notice)
}

// drop removes the stream's conversation and tells the operator why, and
// what could not be removed.
func (s *Stream) drop(notice string) {
	c := s.held
	s.held = nil
	if c == nil {
		return
	}
	err := c.remove()
	if notice != "" {
		s.notify(errors.New(notice))
	}
	s.notify(err)
}

// notify shows the operator each line of err, if any.
func (s *Stream) notify(err error) {
	if err == nil || s.Emit == nil {
		return
	}
	for _, line := range strings.Split(err.Error(), "\n") {
		s.Emit("notice", line)
	}
}

// End removes what the Claude CLI stored of the stream's conversation, as
// the session ends for any reason, and says what it could not remove and
// why. A session that ends without it, as a second Ctrl-C or a kill ends
// one, leaves the file and its lock file to the next session's sweep.
// Satisfies: F1.13.
func (s *Stream) End() error {
	c := s.held
	s.held = nil
	if c == nil {
		return nil
	}
	return c.remove()
}

// newSessionID makes a random version 4 UUID, the form the Claude CLI
// takes as a session id.
func newSessionID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// storedName names the CLI's project folder for one Actor of one Manager
// home, as CLAUDE_CODE_PROJECT_DIR_NAME: 64 hex digits, within the CLI's
// 1 to 64 letters, digits, - or _. The home is part of it: an Actor's
// store key alone is the same in two homes, whose sessions would then
// share a folder and sweep each other's files. It is the home's real path,
// so one home reached through a link and by that path has one folder,
// whose sweep finds what either left.
func storedName(home, actor string) string {
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	key, _ := json.Marshal([]string{"claude-conversation-v1", home, actor})
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])
}

// startConversation makes a new id, holds its lock under
// home/conversations for as long as the session lives, and makes the
// working folder every run of the conversation starts in.
func startConversation(home, actor string, login connection, account string) (*conversation, error) {
	// The lock folder and its files are this user's alone, as the rest of
	// the home is.
	locks := filepath.Join(home, "conversations")
	if err := os.Mkdir(locks, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	c := &conversation{account: account, config: login.ConfigDir, folder: storedName(home, actor)}
	// Another session's sweep can take and remove a new lock file in the
	// moment before it is locked. A sweep removes only lock files it
	// listed, so a second new id cannot meet the same sweep.
	for range 2 {
		c.id = newSessionID()
		f, err := os.OpenFile(filepath.Join(locks, c.id+".lock"), os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
		if err != nil {
			return nil, err
		}
		var st syscall.Stat_t
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil && syscall.Fstat(int(f.Fd()), &st) == nil && st.Nlink > 0 {
			c.lock = f
			break
		}
		f.Close()
	}
	if c.lock == nil {
		return nil, errors.New("conversation lock taken")
	}
	// One folder for every run of the conversation, so whatever the CLI
	// keys by its working folder, such as the cost it restores, carries
	// from one turn to the next.
	dir, err := os.MkdirTemp("", "manager-conversation-")
	if err != nil {
		c.remove()
		return nil, err
	}
	c.dir = dir
	return c, nil
}

// remove deletes the one file the CLI stored for the conversation, then
// its project folder when empty, the working folder and the lock file,
// and releases the lock. It says what it left and why.
func (c *conversation) remove() error {
	err := removeStored(c.config, c.folder, c.id)
	if c.dir != "" {
		_ = os.RemoveAll(c.dir)
	}
	_ = os.Remove(c.lock.Name())
	c.lock.Close()
	return err
}

// storedDir opens config_dir/projects and the Actor's folder in it
// without following a link: config_dir is the account's own, checked
// private as it loads, and nothing below it is followed.
func storedDir(config, folder string) (projects, dir int, err error) {
	const flags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_DIRECTORY | unix.O_NOFOLLOW
	top, err := unix.Open(config, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_DIRECTORY, 0)
	if err != nil {
		return -1, -1, err
	}
	defer unix.Close(top)
	if projects, err = unix.Openat(top, "projects", flags, 0); err != nil {
		return -1, -1, err
	}
	if dir, err = unix.Openat(projects, folder, flags, 0); err != nil {
		unix.Close(projects)
		return -1, -1, err
	}
	return projects, dir, nil
}

// errNotFile marks an entry that is a link, a folder or anything but the
// regular file the CLI stores.
var errNotFile = errors.New("it is not a regular file, such as a link, and Manager removes only the file the Claude CLI stored")

// unlinkRegular removes name in dir when it is a regular file. One already
// gone is no error.
func unlinkRegular(dir int, name string) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return errNotFile
	}
	return unix.Unlinkat(dir, name, 0)
}

// left says what Manager did not remove, why, and what the operator can do.
func left(path string, err error) error {
	return fmt.Errorf("Manager did not remove %s: %v; remove it yourself once no session of yours uses it", path, err)
}

// removeStored removes config_dir/projects/folder/id.jsonl, the one file
// the CLI stores for a conversation Manager started, and then the folder
// when it is empty. More the CLI keeps under the id is reported, never
// removed.
func removeStored(config, folder, id string) error {
	path := filepath.Join(config, "projects", folder)
	projects, dir, err := storedDir(config, folder)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return left(filepath.Join(path, id+".jsonl"), err)
	}
	defer unix.Close(projects)
	defer unix.Close(dir)
	var errs []error
	if err := unlinkRegular(dir, id+".jsonl"); err != nil {
		errs = append(errs, left(filepath.Join(path, id+".jsonl"), err))
	}
	var st unix.Stat_t
	if unix.Fstatat(dir, id, &st, unix.AT_SYMLINK_NOFOLLOW) == nil {
		errs = append(errs, left(filepath.Join(path, id), errors.New("the Claude CLI stored it beside the conversation, and Manager removes only the conversation's own file")))
	}
	_ = unix.Unlinkat(projects, folder, unix.AT_REMOVEDIR)
	return errors.Join(errs...)
}

// storedFile matches the name of a file the CLI stores for a session.
var storedFile = regexp.MustCompile(`^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\.jsonl$`)

// sweep removes what the Actor's sessions that died left: each id.jsonl
// in its own project folder of every Claude CLI account of the connection
// whose lock no live session holds, and every lock file under
// home/conversations that no session holds, whichever Actor's. A link in
// such a file's place stays, and is reported.
// Satisfies: F1.13.
func (c connection) sweep(home string) error {
	locks := filepath.Join(home, "conversations")
	folder := storedName(home, c.Actor)
	var errs []error
	seen := map[string]bool{}
	for _, name := range c.Accounts {
		login := c.logins[name]
		if login.Driver == "claude" && !seen[login.ConfigDir] {
			seen[login.ConfigDir] = true
			errs = append(errs, sweepStored(locks, login.ConfigDir, folder))
		}
	}
	entries, _ := os.ReadDir(locks)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".lock") {
			continue
		}
		if f, err := os.OpenFile(filepath.Join(locks, entry.Name()), os.O_RDWR|syscall.O_NOFOLLOW, 0); err == nil {
			if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
				_ = os.Remove(f.Name())
			}
			f.Close()
		}
	}
	return errors.Join(errs...)
}

// sweepStored removes, from one account's project folder of the Actor,
// each file the CLI stored for a session whose lock file is gone or held
// by no one, with that lock file, and then the folder when it is empty.
func sweepStored(locks, config, folder string) error {
	path := filepath.Join(config, "projects", folder)
	projects, fd, err := storedDir(config, folder)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return left(path, err)
	}
	defer unix.Close(projects)
	dir := os.NewFile(uintptr(fd), path)
	defer dir.Close()
	entries, _ := dir.ReadDir(-1)
	var errs []error
	for _, entry := range entries {
		m := storedFile.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		lock, err := os.OpenFile(filepath.Join(locks, m[1]+".lock"), os.O_RDWR|syscall.O_NOFOLLOW, 0)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			lock = nil
		case err != nil:
			continue
		case syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil:
			// A live session holds it.
			lock.Close()
			continue
		}
		if err := unlinkRegular(int(dir.Fd()), entry.Name()); err != nil {
			errs = append(errs, left(filepath.Join(path, entry.Name()), err))
		}
		if lock != nil {
			_ = os.Remove(lock.Name())
			lock.Close()
		}
	}
	_ = unix.Unlinkat(projects, folder, unix.AT_REMOVEDIR)
	return errors.Join(errs...)
}

// Transcript is a private in-memory handoff between two versions of the
// terminal. Never serialize the Stream itself (callbacks are process-local).
type Transcript struct {
	Binding   string
	History   []exchange
	Truncated bool
}

func (s *Stream) Transcript() Transcript {
	return Transcript{s.binding, slices.Clone(s.history), s.truncated}
}

func (s *Stream) Restore(t Transcript, binding string) error {
	data, err := json.Marshal(t.History)
	if err != nil || len(t.History) > 16 || len(data) > 64<<10 || t.Binding == "" && len(t.History) > 0 || t.Binding != "" && binding != strings.TrimSuffix(t.Binding, " recorded") || s.binding != "" {
		return errors.New("session_connection_changed")
	}
	s.binding, s.history, s.truncated = t.Binding, slices.Clone(t.History), t.Truncated
	return nil
}
