package shell

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The private lock serializes independent sessions even if the Actor has
// multiple task slots. A directory symlink must never redirect saved files.
// Verifies: F1.20.
func TestWorkspaceLease(t *testing.T) {
	home := t.TempDir()
	c := Config{Persist: true}.Bind(home, sha256.Sum256([]byte("one")))
	owner, second := Session{config: c}, Session{config: c}
	defer owner.Close()
	defer second.Close()
	if err := owner.acquire(); err != nil {
		t.Fatal(err)
	}
	if err := second.acquire(); !errors.Is(err, busyWorkspace) {
		t.Fatal("competing writer", err)
	}
	owner.Close()
	if err := second.acquire(); err != nil {
		t.Fatal("failed to resume after close", err)
	}
	redirect := t.TempDir()
	if err := os.Symlink(home, filepath.Join(redirect, "workspaces")); err != nil {
		t.Fatal(err)
	}
	bad := Session{config: c.Bind(redirect, sha256.Sum256([]byte("two")))}
	defer bad.Close()
	if err := bad.acquire(); err == nil {
		t.Fatal("followed directory symlink")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writer := archiveWriter{size: archiveLimit - 1, dest: io.Discard, cancel: cancel}
	if _, err := writer.Write([]byte("xx")); err == nil || ctx.Err() == nil || writer.size != archiveLimit-1 {
		t.Fatal("archive limit not enforced")
	}
	// A save goes to disk and takes no byte bound of its own.
	saved := archiveWriter{size: archiveLimit - 1, dest: io.Discard, cancel: cancel, disk: true}
	if n, err := saved.Write([]byte("xx")); err != nil || n != 2 || saved.size != archiveLimit+1 {
		t.Fatal("bounded a save", n, err)
	}
}

// A fresh Docker process recovers the last successful command's handoff
// and working files. Neither /tmp nor a failed change follows it.
// Verifies: F1.20, S1.19.1.
func TestWorkspaceResume(t *testing.T) {
	c := Config{Executable: os.Getenv("MANAGER_TEST_DOCKER"), Socket: os.Getenv("MANAGER_TEST_SOCKET"), Image: os.Getenv("MANAGER_TEST_IMAGE")}
	if c.Equal(Config{}) {
		t.Skip("set MANAGER_TEST_DOCKER, MANAGER_TEST_SOCKET and MANAGER_TEST_IMAGE")
	}
	c.Persist = true
	home := t.TempDir()
	c = c.Bind(home, sha256.Sum256([]byte("builder")))
	run := func(s *Session, command, want string) {
		t.Helper()
		got, err := s.Run(t.Context(), c, command)
		if err != nil || got != want {
			t.Fatalf("got %q, %v, want %q", got, err, want)
		}
	}
	var first, second, damaged Session
	defer first.Close()
	defer second.Close()
	defer damaged.Close()
	run(&first, "mkdir src && echo 73 >src/value && echo continue >MEMORY.md && echo temp >/tmp/volatile", "exit=0\n")
	run(&first, `printf '%s\n' '#!/bin/sh' 'cat MEMORY.md src/value' >handoff && chmod 0700 handoff`, "exit=0\n")
	run(&first, "echo failed >MEMORY.md; exit 7", "exit=7\n")
	first.Close()
	path := c.store + ".snapshot"
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 || info.Size() > archiveLimit+sha256.Size {
		t.Fatal("unsafe or missing checkpoint", err)
	}
	run(&second, "test ! -e /tmp/volatile && ./handoff", "exit=0\ncontinue\n73\n")
	run(&second, "echo done >MEMORY.md", "exit=0\n")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A failed archive command must not replace the previous good save.
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := second.save(cancelled); err == nil {
		t.Fatal("saved a cancelled checkpoint")
	}
	second.Close()
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
		t.Fatal("failed save replaced the previous checkpoint")
	}
	data[100] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := damaged.Run(t.Context(), c, "echo overwritten >MEMORY.md"); !errors.Is(err, restoreFailed) || strings.Contains(out, "done") {
		t.Fatal("ignored corrupted checkpoint", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
		t.Fatal("replaced damaged checkpoint")
	}
}
