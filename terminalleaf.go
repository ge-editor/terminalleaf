package terminalleaf

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/gecore/excommand"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"
	"github.com/ge-editor/gelog"
	"github.com/ge-editor/keychord"
	"github.com/ge-editor/theme"
)

var _ tree.Leaf = (*TerminalLeaf)(nil)

// TerminalLeaf implements tree.Leaf. Like the other leaves it is used with
// the lock of the UI held (events and draws); what the goroutines of the
// shell share with it is in session.
type TerminalLeaf struct {
	parentLeafType *LeafType
	screen         *screen.Screen
	active         bool
	area           screen.Rect // with the mode line

	keys     *keychord.RootNode // taken before the shell
	prefixed *keychord.RootNode // after BeginPrefix
	prefix   bool
	onClose  func()
	onEdit   func()
	usage    string

	session  *session
	startErr error
	closed   bool
}

// updateMarker is the data of the events that wake the event loop for new
// output.
const updateMarker = "terminalleaf-update"

// --------------------
// Shell
// --------------------

func (t *TerminalLeaf) start(cols, rows int) {
	dir := ""
	if t.parentLeafType.dir != nil {
		dir = t.parentLeafType.dir()
	}
	s, err := startSession(ptyOptions{
		Shell: shellPath(),
		Dir:   dir,
		Env:   shellEnv(os.Environ()),
		Cols:  cols,
		Rows:  rows,
	}, func() bool { return t.screen.Post(tcell.NewEventInterrupt(updateMarker)) })
	if err != nil {
		t.startErr = err
		gelog.Error("terminal: start", "err", err)
		return
	}
	t.startErr = nil
	t.session = s
}

// Restart starts a new shell in the pane after the one of it ended.
func (t *TerminalLeaf) Restart() {
	if t.closed || t.Running() {
		return
	}
	t.session = nil
	t.startErr = nil
	t.Resize(t.area)
}

// Running reports whether the shell of the pane runs.
func (t *TerminalLeaf) Running() bool {
	if t.session == nil {
		return false
	}
	_, exited := t.session.hasExited()
	return !exited
}

// Shutdown ends the shells of all terminals, displayed or not, and waits for
// them (each has hangupGrace). ge calls it when it quits.
func Shutdown() {
	open.Lock()
	sessions := make([]*session, 0, len(open.sessions))
	for s := range open.sessions {
		sessions = append(sessions, s)
	}
	open.Unlock()

	for _, s := range sessions {
		s.close()
	}
	limit := time.After(hangupGrace + 2*drainTime)
	for _, s := range sessions {
		select {
		case <-s.done:
		case <-limit:
			return
		}
	}
}

// --------------------
// Keys
// --------------------

// BeginPrefix makes the next key (or key sequence) one for ge and not for the
// shell. The host ends it with EndPrefix.
func (t *TerminalLeaf) BeginPrefix() { t.prefix = true }

// EndPrefix gives the keys back to the shell, unless a sequence of the
// prefixed keys has begun and is not complete.
func (t *TerminalLeaf) EndPrefix() {
	if !t.prefixed.InPrefix() {
		t.prefix = false
	}
}

// InPrefix reports whether BeginPrefix is in effect.
func (t *TerminalLeaf) InPrefix() bool { return t.prefix }

// SetOnClose sets what closes the pane (the host owns the tree): the keys
// that do it after the shell ended call it.
func (t *TerminalLeaf) SetOnClose(f func()) { t.onClose = f }

// SetOnEdit sets what replaces the pane with an editor of its text (Text):
// the key that does it after the shell ended calls it.
func (t *TerminalLeaf) SetOnEdit(f func()) { t.onEdit = f }

// SetUsage sets the text at the right of the mode line of the active
// terminal: how to get out of it.
func (t *TerminalLeaf) SetUsage(s string) { t.usage = s }

// SendKey types ev into the shell.
func (t *TerminalLeaf) SendKey(ev tcell.EventKey) {
	s := t.session
	if s == nil {
		return
	}
	s.mu.Lock()
	data := encodeKey(ev, s.emu.appCursor)
	if data != nil {
		s.emu.view = 0 // typing goes back to the prompt
	}
	s.mu.Unlock()
	s.send(data)
}

// DispatchKey implements tree.Leaf. A key goes to the shell unless it is
// bound in keys, the prefix is in effect, or the shell ended.
func (t *TerminalLeaf) DispatchKey(ev tcell.EventKey) (string, keychord.KeyDispatchTransition) {
	if t.prefix {
		return t.prefixed.Dispatch(ev)
	}
	if status, res := t.keys.Dispatch(ev); res == keychord.DispatchExecuted || res == keychord.DispatchPrefix {
		return status, res
	}
	if t.Running() {
		t.SendKey(ev)
		return "", keychord.DispatchExecuted
	}
	switch {
	case ev.Key() == tcell.KeyEnter:
		t.Restart()
	case ev.Key() == tcell.KeyCtrlD, ev.Key() == tcell.KeyRune && ev.Str() == "q":
		if t.onClose != nil {
			t.onClose()
		}
	case ev.Key() == tcell.KeyRune && ev.Str() == "e":
		if t.onEdit != nil && t.session != nil {
			t.onEdit()
		}
	}
	return "", keychord.DispatchExecuted
}

// ScrollPages scrolls back by n pages (forward when n is negative).
func (t *TerminalLeaf) ScrollPages(n int) {
	if s := t.session; s != nil {
		s.mu.Lock()
		s.emu.scrollView(n * max(s.emu.rows-1, 1))
		s.mu.Unlock()
	}
}

// --------------------
// Methods of the Leaf interface
// --------------------

func (t *TerminalLeaf) LeafType() tree.LeafType { return t.parentLeafType }

// Resize gives the pane its place. The shell starts here the first time, and
// is told of the new size later.
func (t *TerminalLeaf) Resize(area screen.Rect) {
	t.area = area
	cols, rows := area.Width, area.Height-1 // the mode line
	if t.closed || cols < 1 || rows < 1 {
		return // no room: the shell keeps the size it has
	}
	switch {
	case t.session != nil:
		t.session.resize(cols, rows)
	case t.startErr == nil:
		t.start(cols, rows)
	}
}

func (t *TerminalLeaf) Active(a bool) {
	t.active = a
	if !a {
		t.prefix = false
	}
}

func (t *TerminalLeaf) Kill(leaf tree.Leaf, isActive bool) tree.Leaf { return leaf }
func (t *TerminalLeaf) Resume()                                      {}
func (t *TerminalLeaf) Init()                                        {}

// WillClose ends the shell. The pane cannot be used again.
func (t *TerminalLeaf) WillClose() {
	if t.closed {
		return
	}
	t.closed = true
	if t.session != nil {
		t.session.close()
	}
}

// Commands implements tree.Leaf. The commands of the terminals are global
// (ge/terminal.go).
func (t *TerminalLeaf) Commands() []excommand.ExCommand { return nil }

// --------------------
// Drawing
// --------------------

// Draw implements tree.Leaf. All cells are given to tcell each time: it
// writes only those that changed to the terminal.
func (t *TerminalLeaf) Draw(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	a := t.area
	if a.IsEmpty() {
		return false
	}
	// A wide character of the pane at the left that reaches into this one.
	for y := a.Y; y < a.Y+a.Height; y++ {
		if _, st, w := t.screen.Get(a.X-1, y); w == 2 {
			t.screen.SetContent(a.X-1, y, ' ', nil, st)
		}
	}

	cx, cy := -1, -1
	title, state := "", ""
	if s := t.session; s != nil {
		s.drawn()
		s.mu.Lock()
		e := s.emu
		t.drawCells(e)
		if !e.hideCursor && !s.exited && e.view == 0 && e.cx < a.Width && e.cy < a.Height-1 {
			cx, cy = a.X+e.cx, a.Y+e.cy
		}
		title = e.title
		switch {
		case s.exited:
			state = fmt.Sprintf(" [exited %d  Enter:restart q:close e:edit]", s.code)
		case e.view > 0:
			state = fmt.Sprintf(" [-%d]", e.view)
		}
		s.mu.Unlock()
	} else {
		t.screen.FillRect(a, ' ', theme.ColorDefault)
		if t.startErr != nil && a.Height > 1 {
			t.screen.DrawString(a.X, a.Y, a.Width, t.startErr.Error(), theme.ColorDefault)
			state = " [Enter:retry q:close]"
		}
	}
	t.drawModeline(title, state)

	if t.active {
		// The cursor is where the terminal shows the IME preedit too.
		if cx >= 0 {
			t.screen.ShowCursor(cx, cy)
		} else {
			t.screen.Screen.ShowCursor(-1, -1)
		}
	}
	return false
}

func (t *TerminalLeaf) drawCells(e *emulator) {
	a := t.area
	var lastAttr attr
	style := cellStyle(lastAttr, e.reverseScreen)
	blank := style
	for y := 0; y < a.Height-1; y++ {
		var line []cell
		if y < e.rows {
			line = e.visibleLine(y)
		}
		for x := 0; x < a.Width; {
			if x >= len(line) || x >= e.cols {
				t.screen.SetContent(a.X+x, a.Y+y, ' ', nil, blank)
				x++
				continue
			}
			c := line[x]
			if c.attr != lastAttr {
				lastAttr = c.attr
				style = cellStyle(lastAttr, e.reverseScreen)
			}
			w := int(c.width)
			if c.ch == 0 || w == 0 || x+w > a.Width || c.flags&attrInvisible != 0 {
				t.screen.SetContent(a.X+x, a.Y+y, ' ', nil, style)
				x++
				continue
			}
			t.screen.SetContent(a.X+x, a.Y+y, c.ch, []rune(c.comb), style)
			if w == 2 {
				t.screen.SetContent(a.X+x+1, a.Y+y, 0, nil, style)
			}
			x += w
		}
	}
}

func (t *TerminalLeaf) drawModeline(title, state string) {
	a := t.area
	style := theme.ColorModelineInactive
	if t.active {
		style = theme.ColorModeLineActive
	}
	y := a.Y + a.Height - 1
	left := " [Terminal]" + state
	if title != "" {
		left += " " + title
	}
	usage := t.usage
	if t.prefix {
		usage = "ge key: "
	}
	if !t.active || stringWidth(left)+stringWidth(usage)+2 > a.Width {
		usage = ""
	}
	w := a.Width - stringWidth(usage)
	t.screen.DrawString(a.X, y, w, left, style)
	if usage != "" {
		t.screen.DrawString(a.X+w, y, a.Width-w, usage, style)
	}
}

// cellStyle turns the attributes of a cell into a style. The default colors
// are those of the editor.
func cellStyle(a attr, reverseScreen bool) tcell.Style {
	fg := tcell.NewRGBColor(theme.DefaultColorForegroundRed, theme.DefaultColorForegroundGreen, theme.DefaultColorForegroundBlue)
	bg := theme.ColorDefaultBackground
	if a.fg != colorDefault {
		fg = tcellColor(a.fg)
	}
	if a.bg != colorDefault {
		bg = tcellColor(a.bg)
	}
	// Reversed here, and not with the attribute: the colors are always
	// given, so it is the same on every terminal.
	if (a.flags&attrReverse != 0) != reverseScreen {
		fg, bg = bg, fg
	}
	st := tcell.StyleDefault.Foreground(fg).Background(bg).
		Bold(a.flags&attrBold != 0).
		Dim(a.flags&attrDim != 0).
		Italic(a.flags&attrItalic != 0).
		Blink(a.flags&attrBlink != 0).
		StrikeThrough(a.flags&attrStrike != 0)
	if a.underline != underlineNone {
		if a.ul != colorDefault {
			fg = tcellColor(a.ul)
		}
		st = st.Underline(underlineStyles[a.underline], fg)
	}
	return st
}

var underlineStyles = [...]tcell.UnderlineStyle{
	underlineNone:   tcell.UnderlineStyleNone,
	underlineSingle: tcell.UnderlineStyleSolid,
	underlineDouble: tcell.UnderlineStyleDouble,
	underlineCurly:  tcell.UnderlineStyleCurly,
	underlineDotted: tcell.UnderlineStyleDotted,
	underlineDashed: tcell.UnderlineStyleDashed,
}

func tcellColor(c color) tcell.Color {
	if c.kind() == colorPalette {
		return tcell.PaletteColor(c.index())
	}
	r, g, b := c.rgb()
	return tcell.NewRGBColor(int32(r), int32(g), int32(b))
}
