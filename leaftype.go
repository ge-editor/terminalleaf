// Package terminalleaf is a pane of ge that runs a shell: a terminal inside
// of the screen of ge, like the integrated terminal of VS Code.
//
//	pty.go, pty_linux.go   the shell on a pseudo terminal
//	session.go             the goroutines between the pty and the emulator
//	emulator.go, parser.go the screen of the terminal and the escape sequences
//	keys.go                the bytes of the keys
//	terminalleaf.go        the pane (tree.Leaf)
//
// Everything about terminals stays in this package; ge decides the keys and
// what opens, hides and closes a pane.
package terminalleaf

import (
	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/keychord"
)

// KeymapBinder binds the keys of a new terminal. The keys of keys are taken
// before the shell gets them, so there should be few; those of prefixed work
// after BeginPrefix.
type KeymapBinder func(keys, prefixed *keychord.RootNode, t *TerminalLeaf)

// NewLeafType returns the type of the terminals. dir gives the directory a
// new shell starts in ("" is the working directory of ge).
func NewLeafType(bind KeymapBinder, dir func() string) *LeafType {
	return &LeafType{name: "terminal", bindKeymap: bind, dir: dir}
}

var _ tree.LeafType = (*LeafType)(nil)

// LeafType implements tree.LeafType.
type LeafType struct {
	name       string
	bindKeymap KeymapBinder
	dir        func() string
	ctx        tree.LeafContext
}

// NewLeaf returns a new terminal. Its shell starts when the pane gets its
// size (Resize), so the terminals of a RootTree that is not displayed run
// nothing.
func (v *LeafType) NewLeaf() tree.Leaf {
	t := &TerminalLeaf{
		parentLeafType: v,
		screen:         screen.Get(),
		keys:           keychord.NewRootNode(),
		prefixed:       keychord.NewRootNode(),
	}
	if v.bindKeymap != nil {
		v.bindKeymap(t.keys, t.prefixed, t)
	}
	return t
}

// NewSiblingLeaf returns a new terminal with a shell of its own (a split).
func (v *LeafType) NewSiblingLeaf(direction string, leaf tree.Leaf) tree.Leaf { return v.NewLeaf() }

func (v *LeafType) RealName() string              { return "github.com/ge-editor/terminalleaf" }
func (v *LeafType) Name() string                  { return v.name }
func (v *LeafType) SetRegisteredName(name string) { v.name = name }

func (v *LeafType) SetCtx(ctx *tree.LeafContext) { v.ctx = *ctx }

func (v *LeafType) CancelManager() *gecore.EventCancelManager { return v.ctx.CancelManager }

// DispatchLeafRequest handles no requests.
func (v *LeafType) DispatchLeafRequest(destination, behavior string, flag tree.OpenerFlag, data any, f func(bool, error)) {
}
