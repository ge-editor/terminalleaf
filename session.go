package terminalleaf

import (
	"sync"
	"sync/atomic"
	"time"
)

// session is a running shell and its screen. It has three goroutines, which
// all end when the shell ended or the session was closed:
//
//	read   the output of the pty -> the emulator
//	write  the queue -> the pty
//	wait   waits for the shell, then closes the pty (which ends the others)
type session struct {
	pty ptyProcess

	mu     sync.Mutex // guards emu and what follows
	emu    *emulator
	exited bool
	code   int

	// onUpdate is called (from any goroutine) when there is something new to
	// draw: once until the leaf was drawn (drawn). It reports whether the
	// event loop was woken up.
	onUpdate func() bool
	pending  atomic.Bool

	queue struct {
		sync.Mutex
		data   []byte
		signal chan struct{} // capacity 1
	}

	closeOnce sync.Once
	readDone  chan struct{}
	done      chan struct{} // closed when the shell and the goroutines ended
}

const (
	// maxQueue limits what is typed (or pasted) while no program reads it.
	maxQueue = 1 << 20
	// hangupGrace is how long a shell that is being closed may take to end
	// (bash writes its history) before it is killed.
	hangupGrace = 800 * time.Millisecond
	// drainTime is how long the last output may take to arrive after the
	// shell ended. Without a limit, a program left in the background, which
	// still has the pty open, would keep the session.
	drainTime = 200 * time.Millisecond
)

// open has the sessions that did not end yet, for Shutdown.
var open struct {
	sync.Mutex
	sessions map[*session]struct{}
}

// startFunc is replaced by tests.
var startFunc = startPTY

func startSession(o ptyOptions, onUpdate func() bool) (*session, error) {
	p, err := startFunc(o)
	if err != nil {
		return nil, err
	}
	s := &session{
		pty:      p,
		onUpdate: onUpdate,
		readDone: make(chan struct{}),
		done:     make(chan struct{}),
	}
	s.queue.signal = make(chan struct{}, 1)
	s.emu = newEmulator(o.Cols, o.Rows, s.send)

	open.Lock()
	if open.sessions == nil {
		open.sessions = map[*session]struct{}{}
	}
	open.sessions[s] = struct{}{}
	open.Unlock()

	writeDone := make(chan struct{})
	stopWrite := make(chan struct{})
	go s.readLoop()
	go func() {
		defer close(writeDone)
		s.writeLoop(stopWrite)
	}()
	go func() {
		code := p.Wait()
		select {
		case <-s.readDone:
		case <-time.After(drainTime):
		}
		_ = p.Close()
		<-s.readDone
		close(stopWrite)
		<-writeDone

		s.mu.Lock()
		s.exited, s.code = true, code
		s.mu.Unlock()
		open.Lock()
		delete(open.sessions, s)
		open.Unlock()
		close(s.done)
		s.update()
	}()
	return s, nil
}

func (s *session) readLoop() {
	defer close(s.readDone)
	buf := make([]byte, 32*1024)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.emu.write(buf[:n])
			s.mu.Unlock()
			s.update()
		}
		if err != nil {
			return // EIO: no program has the terminal any more
		}
	}
}

func (s *session) writeLoop(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-s.queue.signal:
		}
		s.queue.Lock()
		data := s.queue.data
		s.queue.data = nil
		s.queue.Unlock()
		if _, err := s.pty.Write(data); err != nil {
			return
		}
	}
}

// send types data. It never waits: a program that does not read its input
// must not stop ge (nor the read loop, which sends the answers of the
// emulator with it).
func (s *session) send(data []byte) {
	if len(data) == 0 {
		return
	}
	s.queue.Lock()
	if len(s.queue.data)+len(data) <= maxQueue {
		s.queue.data = append(s.queue.data, data...)
	}
	s.queue.Unlock()
	select {
	case s.queue.signal <- struct{}{}:
	default:
	}
}

func (s *session) update() {
	if s.pending.CompareAndSwap(false, true) && !s.onUpdate() {
		// Not posted: the queue is full (the loop is awake and draws), or
		// ge gave its terminal away and draws all when it is back.
		s.pending.Store(false)
	}
}

// drawn tells that the screen is about to be read: the output that comes
// from now on calls onUpdate again.
func (s *session) drawn() { s.pending.Store(false) }

func (s *session) resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cols == s.emu.cols && rows == s.emu.rows {
		return
	}
	s.emu.resize(cols, rows)
	if !s.exited {
		_ = s.pty.Resize(cols, rows)
	}
}

func (s *session) hasExited() (code int, exited bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.code, s.exited
}

// close ends the shell. It does not wait for it: done is closed when it
// ended, after hangupGrace at the latest.
func (s *session) close() {
	s.closeOnce.Do(func() {
		s.pty.Hangup()
		go func() {
			select {
			case <-s.done:
			case <-time.After(hangupGrace):
				s.pty.Kill()
			}
		}()
	})
}
