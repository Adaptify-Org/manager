package shell

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// notesEnv names the variable that holds the path of a host shell's notes
// file. Its HOME is the operator's own, so the notes cannot be
// $HOME/MEMORY.md as in a container or a development copy.
const notesEnv = "MANAGER_NOTES"

// Operator says where a host shell runs commands and as whom: the folder
// the operator started a foreground session in, and the few variables of
// that session a login shell needs to find the operator's own profile.
// Only the foreground session command makes one.
// Satisfies: S1.21.5.
type Operator struct {
	Folder string   `json:"folder"`
	Env    []string `json:"env,omitempty"`
	// Manager is how a command of this shell runs this Manager on the
	// session's project: MANAGER_HOME, which Env never holds, the
	// executable and the project's flag, each quoted for a POSIX shell. A
	// send that records a candidate tells the lead the command with it.
	Manager string `json:"manager,omitempty"`
}

// OperatorNames are the variables a host shell takes from the operator's
// session: the home, login shell and command path, who the operator is,
// the language and the temporary folder. The login shell adds the rest
// from the operator's own profile. No other variable of the session, and
// none of these, ever reaches the engine.
var OperatorNames = []string{"HOME", "SHELL", "PATH", "USER", "LOGNAME", "LANG", "TMPDIR"}

// NewOperator takes the folder and the variables OperatorNames lists from
// the operator's session, which getenv reads.
func NewOperator(folder string, getenv func(string) string) Operator {
	o := Operator{Folder: folder}
	for _, name := range OperatorNames {
		if value := getenv(name); value != "" {
			o.Env = append(o.Env, name+"="+value)
		}
	}
	return o
}

// login is the operator's login shell, or /bin/sh when the session named
// none by a whole path.
func (o Operator) login() string {
	for _, v := range o.Env {
		if path, ok := strings.CutPrefix(v, "SHELL="); ok && filepath.IsAbs(path) {
			return path
		}
	}
	return "/bin/sh"
}

// host runs one command on the operator's computer, as the operator,
// through the operator's login shell, in the session's folder, with the
// network and nothing to isolate it. The script travels on stdin, as in a
// development copy, and its deadline, output and record work as there. The
// notes, output files and record lie beside each other under the Manager
// home, and nothing here can stop a command from changing them.
func (s *Session) host(parent context.Context, config Config, script string) (string, error) {
	if config.Operator == nil || !filepath.IsAbs(config.Operator.Folder) || !filepath.IsAbs(config.store) {
		return "", unavailable
	}
	if s.lock == nil {
		s.config = config
		if err := s.acquire(); err != nil {
			return "", err
		}
		// Files of an earlier session go, as in a development copy.
		s.clean(outputs(config.store))
	}
	ctx, cancel := s.commandContext(parent, developDeadline)
	defer cancel()
	s.commands++
	notes := config.store + ".notes"
	if err := os.Mkdir(notes, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", unavailable
	}
	cmd := inGroup(exec.CommandContext(ctx, config.Operator.login(), "-l", "-s"))
	cmd.Dir = config.Operator.Folder
	cmd.Env = append(slices.Clone(config.Operator.Env), recordEnv+"="+records(config.store), notesEnv+"="+filepath.Join(notes, "MEMORY.md"))
	out := &output{cancel: cancel, keep: true, shown: s.call.Shown, path: filepath.Join(outputs(config.store), s.outputName())}
	cmd.Stdout, cmd.Stderr = out, out
	wait, err := s.launch(cmd, script)
	if errors.Is(err, errUnlisted) {
		return "", err
	}
	if err != nil {
		return "", errors.New("host shell unavailable: the login shell or the session's folder is gone")
	}
	err = wait()
	answer, ok := out.result(err, ctx, parent, cmd.ProcessState.ExitCode(), s.deadline(developDeadline))
	if !ok {
		return "", errors.New("host shell stopped or command limit exceeded")
	}
	return answer, nil
}
