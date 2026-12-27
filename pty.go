package terminalleaf

import "errors"

// ptyProcess is a shell that runs on a pseudo terminal. Each OS has its own
// startPTY (pty_linux.go, pty_other.go).
type ptyProcess interface {
	// Read reads the output of the programs, and Write types. Both return an
	// error once the pseudo terminal is closed.
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	// Resize sets the size, which also sends SIGWINCH to the programs.
	Resize(cols, rows int) error
	// Wait waits until the shell ends and returns its exit code. It is
	// called once.
	Wait() int
	// Hangup tells the shell and the program in the foreground that the
	// terminal is gone, and Kill ends the shell for sure. They do nothing
	// after the shell ended.
	Hangup()
	Kill()
	// Close closes the pseudo terminal.
	Close() error
}

type ptyOptions struct {
	Shell      string
	Dir        string
	Env        []string
	Cols, Rows int
}

var errUnsupported = errors.New("the terminal is not available on this OS yet")
