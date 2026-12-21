package direct

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// A private, disposable display hint, never a grant or a source of context.
// A root can have one writer, but only the exact task has its conversation.
type TaskWorker struct {
	ID, Model, Window string
	Working           bool
	Focus             string `json:",omitempty"` // direct child reported by this worker, never a second lease
}

type taskPresence struct {
	TaskWorker
	Identity      string
	FocusIdentity string `json:",omitempty"`
}

// Publish a newly locked inode. A crash or an older launcher taking the
// workspace lock cannot make a previous session look alive again.
func (l *TaskLease) ShowWorker(model, window string) {
	if l == nil || l.worker != nil && l.model == model {
		return
	}
	l.clearWorker()
	l.publishWorker(model, window, '0', TaskNode{})
}

// Replace the locked record as a unit. A reader must never see a child
// paired with an older identity, window or model during a change of focus.
func (l *TaskLease) publishWorker(model, window string, flag byte, child TaskNode) bool {
	if _, err := l.file.Stat(); err != nil || !validModelID(model) {
		return false
	}
	b, err := json.Marshal(taskPresence{TaskWorker: TaskWorker{ID: l.id, Model: model, Window: window, Focus: child.ID}, Identity: l.identity, FocusIdentity: child.identity})
	if err != nil || len(b) > 8191 {
		return false
	}
	f, err := os.CreateTemp(l.store.dir, ".worker-")
	if err != nil {
		return false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		if _, err = f.Write(append([]byte{flag}, b...)); err == nil && os.Rename(f.Name(), l.dir+".worker") == nil {
			if l.worker != nil {
				l.worker.Close()
			}
			l.worker, l.model, l.window, l.focus = f, model, window, child.ID
			return true
		}
	}
	f.Close()
	os.Remove(f.Name())
	return false
}
func (l *TaskLease) markWorking(flag byte) {
	if l.worker != nil {
		if l.focus != "" {
			if !l.publishWorker(l.model, l.window, flag, TaskNode{}) {
				l.clearWorker()
			}
			return
		}
		if _, err := l.worker.WriteAt([]byte{flag}, 0); err != nil {
			l.clearWorker()
		}
	}
}
func (l *TaskLease) clearWorker() {
	if l.worker != nil {
		os.Remove(l.dir + ".worker")
		l.worker.Close()
		l.worker = nil
		l.model, l.focus = "", ""
	}
}

// A missing lock means idle. All other errors are unknown, not idle.
// Probe with a shared nonblocking lock; never create or modify any file.
func taskLock(path string) (*os.File, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, os.IsNotExist(err)
	}
	st, err := f.Stat()
	if err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0077 == 0 {
		stat := st.Sys().(*syscall.Stat_t)
		if stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1 {
			err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
			if err == syscall.EWOULDBLOCK {
				return f, false
			}
			f.Close()
			return nil, err == nil
		}
	}
	f.Close()
	return nil, false
}

// Workers is keyed by workspace. An entry without an ID means this
// workspace may be busy but no task session could be verified.
func (s *TreeStore) Workers(t TaskTree) map[string]TaskWorker {
	out := make(map[string]TaskWorker)
	for _, id := range t.Roots {
		if !spaceKey.MatchString(id) {
			continue
		}
		path := filepath.Join(s.dir, id)
		lock, free := taskLock(path + ".lock")
		if free {
			continue
		}
		var worker TaskWorker
		if lock != nil {
			lock.Close()
			if f, _ := taskLock(path + ".worker"); f != nil {
				b, err := io.ReadAll(io.LimitReader(f, 8193))
				f.Close()
				var p taskPresence
				if err == nil && len(b) > 1 && len(b) <= 8192 && (b[0] == '0' || b[0] == '1') && json.Unmarshal(b[1:], &p) == nil && validModelID(p.Model) {
					if n := t.Node(p.ID); n.Root() == id && n.identity == p.Identity {
						worker = p.TaskWorker
						worker.Working = b[0] == '1'
						child := t.Node(worker.Focus)
						if !worker.Working || n.Closed || child.Parent != n.ID || child.Closed || child.identity != p.FocusIdentity {
							worker.Focus = ""
						}
					}
				}
			}
		}
		out[id] = worker
	}
	return out
}
