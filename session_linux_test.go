package terminalleaf

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func startTest(t *testing.T) *session {
	t.Helper()
	s, err := startSession(ptyOptions{
		Shell: "/bin/sh", Dir: t.TempDir(),
		Env:  []string{"PATH=" + os.Getenv("PATH"), "PS1=$ ", "TERM=xterm-256color"},
		Cols: 80, Rows: 24,
	}, func() bool { return true })
	if err != nil {
		t.Skip("no pty: ", err)
	}
	t.Cleanup(func() { s.close(); <-s.done })
	return s
}

func (s *session) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return screenText(s.emu)
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("timeout: ", what)
}

func (s *session) waitText(t *testing.T, want string) {
	t.Helper()
	waitFor(t, fmt.Sprintf("%q", want), func() bool { return strings.Contains(s.text(), want) })
}

func (s *session) waitDone(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end")
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestSessionRunsShell(t *testing.T) {
	s := startTest(t)
	s.waitText(t, "$")
	s.send([]byte("echo a$((1+1))b 日本; tty; stty size\r"))
	s.waitText(t, "a2b 日本")
	s.waitText(t, "/dev/pts/")
	s.waitText(t, "24 80")
}

func TestSessionInterruptAndResize(t *testing.T) {
	s := startTest(t)
	s.send([]byte("trap 'echo got-winch' WINCH; echo ready$((1))\r"))
	s.waitText(t, "ready1")
	s.send([]byte("sleep 100; echo rc=$?\r"))
	time.Sleep(100 * time.Millisecond)
	s.send([]byte{3}) // Ctrl+C
	s.send([]byte("echo after$((2))\r"))
	s.waitText(t, "after2")

	s.resize(100, 30)
	s.send([]byte("stty size\r"))
	s.waitText(t, "30 100")
	s.waitText(t, "got-winch")
}

func TestSessionExitCode(t *testing.T) {
	s := startTest(t)
	s.send([]byte("exit 3\r"))
	s.waitDone(t)
	if code, exited := s.hasExited(); !exited || code != 3 {
		t.Fatal(code, exited)
	}
	// What is still called on it does no harm.
	s.send([]byte("x"))
	s.resize(10, 10)
	s.close()
}

// A program in the background keeps the pty open after the shell ended.
func TestSessionEndsWithBackgroundProgram(t *testing.T) {
	s := startTest(t)
	s.send([]byte("(trap '' HUP; sleep 3) & exit\r"))
	start := time.Now()
	s.waitDone(t)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatal("waited for the program in the background: ", d)
	}
}

func TestSessionCloseEndsPrograms(t *testing.T) {
	s := startTest(t)
	s.waitText(t, "$")
	pid := s.pty.(*linuxPTY).cmd.Process.Pid
	s.send([]byte("sh -c 'echo pid=$$; exec sleep 100'\r"))
	child := 0
	waitFor(t, "pid", func() bool {
		for _, line := range strings.Split(s.text(), "\n") {
			if n, _ := fmt.Sscanf(line, "pid=%d", &child); n == 1 {
				return true
			}
		}
		return false
	})
	s.close()
	s.waitDone(t)
	waitFor(t, "the processes to end", func() bool { return !alive(pid) && !alive(child) })
}

// A shell that ignores the hangup is killed.
func TestSessionCloseKills(t *testing.T) {
	s := startTest(t)
	s.send([]byte("trap '' HUP; echo ok$((1)); while :; do sleep 1; done\r"))
	s.waitText(t, "ok1")
	s.close()
	s.waitDone(t)
}

// Input that no program reads must not block the caller.
func TestSessionSendDoesNotBlock(t *testing.T) {
	s := startTest(t)
	s.send([]byte("stty -icanon -echo; echo ok$((1)); sleep 100\r"))
	s.waitText(t, "ok1")
	finished := make(chan struct{})
	go func() {
		for range 300 {
			s.send(make([]byte, 10000))
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked")
	}
}

func TestSessionsDoNotLeak(t *testing.T) {
	fds := func() int {
		d, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Skip(err)
		}
		return len(d)
	}
	startTest(t).close() // what the runtime opens once
	time.Sleep(300 * time.Millisecond)
	g, f := runtime.NumGoroutine(), fds()

	var all []*session
	for i := range 12 {
		s := startTest(t)
		all = append(all, s)
		if i%2 == 0 {
			s.send([]byte("exit\r"))
		} else {
			s.send([]byte("seq 1 100000\r"))
		}
	}
	Shutdown()
	for _, s := range all {
		s.waitDone(t)
	}
	open.Lock()
	n := len(open.sessions)
	open.Unlock()
	if n != 0 {
		t.Errorf("%d sessions are still registered", n)
	}
	waitFor(t, "goroutines and descriptors", func() bool {
		return runtime.NumGoroutine() <= g && fds() <= f
	})
}
