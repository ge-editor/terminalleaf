package terminalleaf

import (
	"testing"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/keychord"
)

func TestText(t *testing.T) {
	e := newEmulator(10, 3, nil)
	e.write([]byte("$ one\r\n0123456789abcdefghijKLM\r\n\x1b[31m123456789日本\x1b[0m\r\n\r\nend  \r\n"))
	want := "$ one\n0123456789abcdefghijKLM\n123456789日本\n\nend\n"
	if got := e.text(); got != want {
		t.Fatalf("%q", got)
	}
	e.resize(20, 4)
	if got := e.text(); got != want {
		t.Fatalf("resized %q", got)
	}
	e.write([]byte("\x1b[?1049hALT"))
	if got := e.text(); got != want {
		t.Fatalf("alt %q", got)
	}
}

// e after the shell ended asks for the editor; while it runs, or when it
// could not be started, it does not.
func TestEditKey(t *testing.T) {
	n := 0
	leaf := &TerminalLeaf{keys: keychord.NewRootNode(), prefixed: keychord.NewRootNode()}
	leaf.SetOnEdit(func() { n++ })
	e := *tcell.NewEventKey(tcell.KeyRune, "e", tcell.ModNone)

	leaf.DispatchKey(e)
	if n != 0 {
		t.Fatal("no shell was started")
	}
	leaf.session = &session{emu: newEmulator(10, 3, nil)}
	leaf.session.queue.signal = make(chan struct{}, 1)
	leaf.DispatchKey(e)
	if n != 0 || string(leaf.session.queue.data) != "e" {
		t.Fatal("the key is not for the shell")
	}
	leaf.session.exited = true
	leaf.DispatchKey(e)
	if n != 1 {
		t.Fatalf("called %d times", n)
	}
}
