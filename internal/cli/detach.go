package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"manager/internal/project"
	"manager/runtime"
)

// A detached conversation lives in one process with a private Unix socket.
// It serves one turn at a time and forgets the transcript on exit.
// Satisfies: F1.13.
const sessionIdle = 30 * time.Minute

var sessionID = regexp.MustCompile("^[A-Z2-7]{26}$")
var unavailable = errors.New("session unavailable for this project and Actor")

type sessionRequest struct {
	Actor string
	Op    string
	Data  []byte
}

func sessionSocket(dir, id string) string {
	return filepath.Join(dir, "s-"+id+".sock")
}

func detachSession(dir, name, id string) error {
	return background(dir, "detached session", "__session", name, id)
}

// Only the readiness pipe is shared with the caller. Provider logins and
// terminal descriptors stay with the foreground command.
func background(dir, label string, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.Getenv("TMPDIR")}
	ready, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer ready.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	defer cmd.Process.Release()
	if pipe, ok := ready.(*os.File); ok {
		pipe.SetReadDeadline(time.Now().Add(8 * time.Second))
	}
	line, err := bufio.NewReader(ready).ReadString('\n')
	if err != nil || line != "ready\n" {
		return fmt.Errorf("could not start %s, check the project and Manager home path length", label)
	}
	return nil
}

func serveSession(name, id string) error {
	dir, err := os.Getwd()
	if err != nil || !sessionID.MatchString(id) || project.CheckHome(dir) != nil {
		return unavailable
	}
	h, err := open(project.Project{Dir: dir})
	if err != nil {
		return err
	}
	s, err := h.Session(name, id)
	if err != nil {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sessionSocket(dir, id), Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	release, err := markSession(dir, name, id)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := interrupt()
	defer cancel()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	if _, err := fmt.Println("ready"); err != nil {
		return err
	}
	os.Stdout.Close()
	for {
		listener.SetDeadline(time.Now().Add(sessionIdle))
		conn, err := listener.AcceptUnix()
		if err != nil {
			if failure, ok := err.(net.Error); ctx.Err() != nil || ok && failure.Timeout() {
				return nil
			}
			return err
		}
		if serveTurn(ctx, conn, s, name, id) {
			return nil
		}
	}
}

func serveTurn(ctx context.Context, conn net.Conn, s *runtime.Session, name, id string) bool {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var req sessionRequest
	if json.NewDecoder(io.LimitReader(conn, 2<<20)).Decode(&req) != nil || req.Actor != name {
		return false
	}
	enc := json.NewEncoder(conn)
	write := func(event sessionEvent) error {
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return enc.Encode(event)
	}
	switch req.Op {
	case "attach":
		write(sessionEvent{Type: "session", SessionID: id})
	case "close":
		write(sessionEvent{Type: "closed", SessionID: id})
		return true
	case "turn":
		conn.SetReadDeadline(time.Time{})
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			var b [1]byte
			conn.Read(b[:])
			cancel()
		}()
		turn(ctx, s, req.Data, write)
	}
	return false
}

func remote(ctx context.Context, dir, id, name, op string, data []byte, write eventSink) error {
	if !sessionID.MatchString(id) || project.CheckHome(dir) != nil {
		return unavailable
	}
	conn, err := net.DialTimeout("unix", sessionSocket(dir, id), time.Second)
	if err != nil {
		return unavailable
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := json.NewEncoder(conn).Encode(sessionRequest{Actor: name, Op: op, Data: data}); err != nil {
		return unavailable
	}
	decoder := json.NewDecoder(conn)
	for {
		var event sessionEvent
		if err := decoder.Decode(&event); err != nil {
			return unavailable
		}
		if err := write(event); err != nil {
			return err
		}
		if event.Type == "result" || event.Type == "session" || event.Type == "closed" {
			return nil
		}
	}
}
