package loop

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"

	"github.com/SARTHAK2511/GoHand/internal/providers/copilot"
)

// SessionDir is H: $FREEHAND_SESSION (default /freehand), normalised like pathlib.Path.
func SessionDir() string {
	v, ok := os.LookupEnv("FREEHAND_SESSION")
	if !ok {
		v = "/freehand"
	}
	return pathNorm(v)
}

// Main is agent.main(): the process exit code.
func Main() int { return MainWith(nil) }

// MainWith is Main for a caller that is an interface of the agent (`gohand drive`, the parity driver): setup gets
// the agent before it runs, to set Steerable and to start whatever types into it.
func MainWith(setup func(*Agent)) int {
	defer copilot.CloseAll() // the bridge's atexit hook
	agent, err := NewAgent(SessionDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Traceback (most recent call last):\n"+err.Error())
		return 1
	}
	if setup != nil {
		setup(agent)
	}
	// KeyboardInterrupt: the command's own session never sees Ctrl-C, so kill it, then take the crash path.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT)
	go func() {
		<-sig
		agent.KillProc()
		copilot.CloseAll()
		os.Exit(agent.crash("KeyboardInterrupt"))
	}()
	return agent.main()
}

func (a *Agent) main() (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = a.crash(fmt.Sprintf("%v", r) + "\n\n" + string(debug.Stack()))
		}
	}()
	rc, err := a.Run()
	if err != nil {
		var busy *SessionBusy
		if errors.As(err, &busy) {
			// Another process owns the session. Its files are current; this process loaded nothing to save.
			a.log("not started: " + busy.Error())
			return 2
		}
		return a.crash(err.Error())
	}
	return rc
}

// crash is main()'s BaseException path: log the traceback, mark the session errored and keep what can be kept.
func (a *Agent) crash(tb string) (code int) {
	defer func() {
		if r := recover(); r != nil {
			code = 1
		}
	}()
	a.log("crash:\n" + tb)
	a.meta.Set("status", "error")
	a.addInt("crashes", 1)
	a.meta.Set("finish_summary", "harness process crashed; see .state/last_error.txt")
	if a.stateLoaded {
		func() {
			defer func() { _ = recover() }()
			a.saveTranscript(false)
			a.saveMeta()
		}()
	}
	_ = os.WriteFile(filepath.Join(a.stateDir, "last_error.txt"), []byte(tb), 0o666)
	return 1
}
