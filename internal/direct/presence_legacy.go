package direct

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Older clients have only a lock. Ask the system lsof about these exact
// private files, then only the cwd of their owners. No process arguments,
// transcript, global process listing or path traversal. A PID or path alone
// is not sufficient: the directory must also reproduce the session scope.
func locateLegacy(locks map[string]int, rows []SessionPresence) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	user := strconv.Itoa(os.Geteuid())
	read := func(args ...string) map[string]string {
		cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", append([]string{"-nP", "-a", "-u", user, "-F0pn"}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		out, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(out, 128<<10))
		out.Close()
		if cmd.Wait() != nil || err != nil || len(data) >= 128<<10 {
			return nil
		}
		result := map[string]string{}
		var pid string
		for field := range strings.SplitSeq(string(data), "\x00") {
			field = strings.TrimPrefix(field, "\n")
			if id, ok := strings.CutPrefix(field, "p"); ok {
				pid = ""
				if n, e := strconv.Atoi(id); e == nil && n > 1 {
					pid = strconv.Itoa(n)
				}
			} else if name, ok := strings.CutPrefix(field, "n"); ok && pid != "" {
				result[pid] = name
			}
		}
		return result
	}
	var files, ids []string
	for path := range locks {
		files = append(files, path)
	}
	owners := read(files...)
	for pid, path := range owners {
		if _, ok := locks[path]; ok {
			ids = append(ids, pid)
		}
	}
	if len(ids) == 0 {
		return
	}
	for pid, dir := range read("-d", "cwd", "-p", strings.Join(ids, ",")) {
		path := owners[pid]
		i, ok := locks[path]
		if ok && personalScope(filepath.Base(filepath.Dir(filepath.Dir(path))), dir) {
			rows[i].Directory = dir
		}
	}
}
