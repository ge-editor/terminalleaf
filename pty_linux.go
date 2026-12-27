package terminalleaf

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

type linuxPTY struct {
	master *os.File
	cmd    *exec.Cmd

	mu    sync.Mutex
	ended bool // Wait returned: the pid may belong to another process now
}

// openPTY opens a pseudo terminal, without cgo (openpty of libc does the
// same).
func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	var n int
	err = control(master, func(fd int) (err error) {
		if n, err = unix.IoctlGetInt(fd, unix.TIOCGPTN); err != nil {
			return err
		}
		return unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0) // unlock the slave
	})
	if err == nil {
		slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	}
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// control runs fn with the descriptor of f. Not f.Fd(): it makes the file
// blocking, and then Close does not end a Read that waits.
func control(f *os.File, fn func(fd int) error) error {
	c, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := c.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		return err
	}
	return ferr
}

func setSize(f *os.File, cols, rows int) error {
	return control(f, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	})
}

func startPTY(o ptyOptions) (ptyProcess, error) {
	master, slave, err := openPTY()
	if err != nil {
		return nil, fmt.Errorf("pty: %w", err)
	}
	defer slave.Close() // the shell has its own copies

	// The size is set before the shell starts, so its first prompt is right.
	if err := setSize(master, o.Cols, o.Rows); err != nil {
		master.Close()
		return nil, fmt.Errorf("pty: %w", err)
	}

	cmd := exec.Command(o.Shell)
	cmd.Dir, cmd.Env = o.Dir, o.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	// A session of its own whose controlling terminal is the slave: Ctrl+C
	// and Ctrl+Z are then signals for the jobs of this shell, and never for
	// ge.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		return nil, err
	}
	return &linuxPTY{master: master, cmd: cmd}, nil
}

func (p *linuxPTY) Read(b []byte) (int, error)  { return p.master.Read(b) }
func (p *linuxPTY) Write(b []byte) (int, error) { return p.master.Write(b) }
func (p *linuxPTY) Close() error                { return p.master.Close() }

func (p *linuxPTY) Resize(cols, rows int) error { return setSize(p.master, cols, rows) }

func (p *linuxPTY) Wait() int {
	err := p.cmd.Wait()
	p.mu.Lock()
	p.ended = true
	p.mu.Unlock()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()) // as a shell reports it
		}
		return exit.ExitCode()
	}
	return 0
}

func (p *linuxPTY) Hangup() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended {
		return
	}
	pid := p.cmd.Process.Pid
	// The job in the foreground has a process group of its own.
	_ = control(p.master, func(fd int) error {
		if pgid, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err == nil && pgid > 1 && pgid != pid {
			_ = unix.Kill(-pgid, unix.SIGHUP)
		}
		return nil
	})
	// The shell passes it on to its jobs. SIGCONT: it may be stopped.
	_ = unix.Kill(-pid, unix.SIGHUP)
	_ = unix.Kill(-pid, unix.SIGCONT)
}

func (p *linuxPTY) Kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ended {
		_ = unix.Kill(-p.cmd.Process.Pid, unix.SIGKILL)
	}
}
