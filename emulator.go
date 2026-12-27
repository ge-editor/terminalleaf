package terminalleaf

import "slices"

// emulator is the state of the screen of a terminal: what xterm keeps of the
// bytes a program wrote. It knows nothing of ge, of tcell or of the pty; the
// parser (parser.go) turns the bytes into calls of its methods, and the leaf
// draws its cells. It is not safe for concurrent use: session.mu guards it.
type emulator struct {
	cols, rows int

	main, alt buffer
	buf       *buffer // main or alt

	cx, cy   int
	wrapNext bool // the last column was written: the next character wraps
	attr     attr
	charsets [2]byte // G0, G1: 'B' (ASCII) or '0' (line drawing)
	shift    int     // the one in use

	top, bottom int // scroll region, inclusive
	tabs        []bool

	appCursor, appKeypad  bool
	origin, insert        bool
	autowrap, newlineMode bool
	hideCursor            bool
	reverseScreen         bool
	bracketedPaste        bool

	title string
	last  rune // for REP

	scrollback [][]cell // the lines that left the top of main, the oldest first
	view       int      // how many lines the user scrolled back

	// reply sends the answer to a query of the program.
	reply func([]byte)

	parser parser
}

// buffer is the lines of the main or of the alternate screen. A line may be
// longer than the screen is wide: the screen was made narrower, and the end
// is kept for when it is made wider again.
type buffer struct {
	lines [][]cell
	saved savedCursor
}

type savedCursor struct {
	cx, cy   int
	wrapNext bool
	attr     attr
	charsets [2]byte
	shift    int
	origin   bool
}

// maxScrollback is the number of lines kept above the screen.
const maxScrollback = 5000

const tabWidth = 8

func newEmulator(cols, rows int, reply func([]byte)) *emulator {
	if reply == nil {
		reply = func([]byte) {}
	}
	e := &emulator{cols: max(cols, 1), rows: max(rows, 1), reply: reply}
	e.reset()
	return e
}

// reset is the power-on state (RIS). The scrollback is kept.
func (e *emulator) reset() {
	e.main = buffer{lines: e.newLines()}
	e.alt = buffer{lines: e.newLines()}
	e.buf = &e.main
	e.cx, e.cy = 0, 0
	e.softReset()
	e.main.saved = e.cursorState()
	e.alt.saved = e.main.saved
	e.reverseScreen, e.newlineMode, e.bracketedPaste = false, false, false
	e.tabs = nil
	e.growTabs()
	e.view = 0
	e.title = ""
}

// softReset is DECSTR.
func (e *emulator) softReset() {
	e.wrapNext = false
	e.attr = attr{}
	e.charsets = [2]byte{'B', 'B'}
	e.shift = 0
	e.top, e.bottom = 0, e.rows-1
	e.appCursor, e.appKeypad = false, false
	e.origin, e.insert = false, false
	e.autowrap = true
	e.hideCursor = false
}

func (e *emulator) newLines() [][]cell {
	lines := make([][]cell, e.rows)
	for i := range lines {
		lines[i] = e.newLine()
	}
	return lines
}

func (e *emulator) newLine() []cell {
	line := make([]cell, e.cols)
	b := blankCell(e.attr)
	for i := range line {
		line[i] = b
	}
	return line
}

func (e *emulator) growTabs() {
	for i := len(e.tabs); i < e.cols; i++ {
		e.tabs = append(e.tabs, i%tabWidth == 0)
	}
}

// --------------------
// Size
// --------------------

// resize gives the screen a new size. The lines are not wrapped again: the
// shell draws its prompt again when it is told of the new size, and so do
// the full-screen programs.
func (e *emulator) resize(cols, rows int) {
	cols, rows = max(cols, 1), max(rows, 1)
	if cols == e.cols && rows == e.rows {
		return
	}
	oldRows := e.rows
	e.cols = cols

	for _, b := range []*buffer{&e.main, &e.alt} {
		for i, line := range b.lines {
			for len(line) < cols {
				line = append(line, cell{width: 1})
			}
			b.lines[i] = line
		}
	}

	// The cursor of the main screen: the current one, or the one saved when
	// the alternate screen was entered.
	mainCy := &e.cy
	if e.buf == &e.alt {
		mainCy = &e.main.saved.cy
	}
	e.rows = rows
	if rows < oldRows {
		// The lines below the cursor go first, then those of the top, into
		// the scrollback.
		drop := oldRows - rows
		below := min(drop, oldRows-1-*mainCy)
		e.main.lines = e.main.lines[:oldRows-below]
		if n := drop - below; n > 0 {
			for _, line := range e.main.lines[:n] {
				e.pushScrollback(line)
			}
			e.main.lines = slices.Clone(e.main.lines[n:])
			*mainCy -= n
		}

		drop = oldRows - rows
		if e.buf == &e.alt {
			below = min(drop, oldRows-1-e.cy)
			e.cy -= drop - below
			e.alt.lines = slices.Clone(e.alt.lines[drop-below : oldRows-below])
		} else {
			e.alt.lines = e.alt.lines[:rows]
		}
	} else if rows > oldRows {
		// Lines of the scrollback come back at the top.
		grow := rows - oldRows
		n := min(grow, len(e.scrollback))
		at := len(e.scrollback) - n
		var lines [][]cell
		for _, line := range e.scrollback[at:] {
			lines = append(lines, e.padded(line))
		}
		e.scrollback = e.scrollback[:at]
		e.main.lines = append(lines, e.main.lines...)
		*mainCy += n
		for len(e.main.lines) < rows {
			e.main.lines = append(e.main.lines, padBlank(nil, cols))
		}
		for len(e.alt.lines) < rows {
			e.alt.lines = append(e.alt.lines, padBlank(nil, cols))
		}
	}

	e.top, e.bottom = 0, rows-1
	e.cx = min(e.cx, cols-1)
	e.cy = min(max(e.cy, 0), rows-1)
	e.wrapNext = false
	for _, b := range []*buffer{&e.main, &e.alt} {
		b.saved.cx = min(b.saved.cx, cols-1)
		b.saved.cy = min(max(b.saved.cy, 0), rows-1)
		b.saved.wrapNext = false
	}
	e.growTabs()
	e.view = min(e.view, len(e.scrollback))
}

func padBlank(line []cell, cols int) []cell {
	for len(line) < cols {
		line = append(line, cell{width: 1})
	}
	return line
}

func (e *emulator) padded(line []cell) []cell { return padBlank(slices.Clone(line), e.cols) }

// --------------------
// Scrolling
// --------------------

// pushScrollback keeps a copy of line, without the blanks at its end.
func (e *emulator) pushScrollback(line []cell) {
	n := len(line)
	for n > 0 && line[n-1] == (cell{width: 1}) {
		n--
	}
	e.scrollback = append(e.scrollback, slices.Clone(line[:n]))
	// Cut in batches: cutting one line each time would copy all of them for
	// every line of output.
	if len(e.scrollback) > maxScrollback+maxScrollback/4 {
		e.scrollback = slices.Clone(e.scrollback[len(e.scrollback)-maxScrollback:])
	}
	if e.view > 0 {
		e.view++ // what the user looks at stays where it is
	}
	e.view = min(e.view, len(e.scrollback))
}

// scrollUp moves the lines top..bottom up by n: blank lines come in at the
// bottom. The lines that leave the main screen at its top are kept.
func (e *emulator) scrollUp(top, bottom, n int) {
	n = min(n, bottom-top+1)
	if n <= 0 {
		return
	}
	lines := e.buf.lines
	if e.buf == &e.main && top == 0 {
		for _, line := range lines[:n] {
			e.pushScrollback(line)
		}
	}
	gone := slices.Clone(lines[top : top+n])
	copy(lines[top:], lines[top+n:bottom+1])
	for i, line := range gone {
		lines[bottom-n+1+i] = e.cleared(line)
	}
}

// scrollDown moves the lines top..bottom down by n.
func (e *emulator) scrollDown(top, bottom, n int) {
	n = min(n, bottom-top+1)
	if n <= 0 {
		return
	}
	lines := e.buf.lines
	gone := slices.Clone(lines[bottom-n+1 : bottom+1])
	copy(lines[top+n:bottom+1], lines[top:bottom+1-n])
	for i, line := range gone {
		lines[top+i] = e.cleared(line)
	}
}

// cleared blanks line (which is reused) and cuts what is beyond the screen.
func (e *emulator) cleared(line []cell) []cell {
	line = line[:e.cols]
	b := blankCell(e.attr)
	for i := range line {
		line[i] = b
	}
	return line
}

// scrollView moves the view by n lines, up (into the scrollback) when n is
// positive. The alternate screen has no scrollback.
func (e *emulator) scrollView(n int) {
	if e.buf == &e.alt {
		e.view = 0
		return
	}
	e.view = min(max(e.view+n, 0), len(e.scrollback))
}

// visibleLine is the line shown at row y. It may be shorter than the screen.
func (e *emulator) visibleLine(y int) []cell {
	if e.view > 0 {
		i := len(e.scrollback) - e.view + y
		if i < len(e.scrollback) {
			return e.scrollback[i]
		}
		y = i - len(e.scrollback)
	}
	return e.buf.lines[y]
}

// --------------------
// Text
// --------------------

func (e *emulator) print(r rune) {
	if e.charsets[e.shift] == '0' && r >= '`' && r <= '~' {
		r = lineDrawing[r-'`']
	}
	w := runeWidth(r)
	if w == 0 {
		e.combine(r)
		return
	}
	if w > e.cols {
		r, w = '\ufffd', 1
	}
	if e.wrapNext && e.autowrap {
		e.buf.lines[e.cy][e.cols-1].flags |= attrWrapped
		e.cx = 0
		e.lineFeed()
	}
	e.wrapNext = false
	if e.cx+w > e.cols {
		if e.autowrap {
			e.eraseCells(e.cy, e.cx, e.cols)
			e.buf.lines[e.cy][e.cols-1].flags |= attrWrapped
			e.cx = 0
			e.lineFeed()
		} else {
			e.cx = e.cols - w
		}
	}
	if e.insert {
		e.insertBlanks(w)
	}
	line := e.buf.lines[e.cy]
	e.splitWide(line, e.cx)
	e.splitWide(line, e.cx+w)
	line[e.cx] = cell{ch: r, width: uint8(w), attr: e.attr}
	if w == 2 {
		line[e.cx+1] = cell{width: 0, attr: e.attr}
	}
	e.last = r
	e.cx += w
	if e.cx >= e.cols {
		e.cx = e.cols - 1
		e.wrapNext = true
	}
}

// combine adds r, which has no width, to the character before the cursor.
func (e *emulator) combine(r rune) {
	x := e.cx
	if !e.wrapNext {
		x--
	}
	line := e.buf.lines[e.cy]
	if x > 0 && line[x].width == 0 {
		x--
	}
	if x < 0 || line[x].ch == 0 || len(line[x].comb) >= maxCombining {
		return
	}
	line[x].comb += string(r)
}

// splitWide blanks both halves of the wide character whose right half is at
// x: what is written (or erased) from x on, or up to x, cuts it.
func (e *emulator) splitWide(line []cell, x int) {
	if x <= 0 || x >= len(line) || line[x].width != 0 {
		return
	}
	line[x-1] = cell{width: 1, attr: line[x-1].attr}
	line[x] = cell{width: 1, attr: line[x].attr}
}

// lineDrawing is the "special graphics" character set (ESC ( 0) from '`'.
var lineDrawing = []rune("◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·")

func (e *emulator) lineFeed() {
	switch {
	case e.cy == e.bottom:
		e.scrollUp(e.top, e.bottom, 1)
	case e.cy < e.rows-1:
		e.cy++
	}
}

func (e *emulator) reverseIndex() {
	switch {
	case e.cy == e.top:
		e.scrollDown(e.top, e.bottom, 1)
	case e.cy > 0:
		e.cy--
	}
	e.wrapNext = false
}

func (e *emulator) carriageReturn() { e.cx, e.wrapNext = 0, false }

func (e *emulator) backspace() {
	if e.cx > 0 {
		e.cx--
	}
	e.wrapNext = false
}

// tab moves to the nth tab stop, to the left when n is negative.
func (e *emulator) tab(n int) {
	if n > 0 && e.wrapNext {
		return // at the edge already; the next character still wraps
	}
	step := 1
	if n < 0 {
		step, n = -1, -n
	}
	for ; n > 0; n-- {
		x := e.cx + step
		for x > 0 && x < e.cols-1 && !e.tabs[x] {
			x += step
		}
		if x < 0 || x >= e.cols {
			break
		}
		e.cx = x
	}
	e.wrapNext = false
}

// --------------------
// Cursor
// --------------------

// moveTo puts the cursor at column x and row y, which counts from the top of
// the scroll region in origin mode.
func (e *emulator) moveTo(x, y int) {
	lo, hi := 0, e.rows-1
	if e.origin {
		lo, hi = e.top, e.bottom
		y += e.top
	}
	e.cx = min(max(x, 0), e.cols-1)
	e.cy = min(max(y, lo), hi)
	e.wrapNext = false
}

// moveRows moves the cursor by n rows; it stops at the scroll region when it
// starts inside of it.
func (e *emulator) moveRows(n int) {
	lo, hi := 0, e.rows-1
	if e.cy >= e.top {
		lo = e.top
	}
	if e.cy <= e.bottom {
		hi = e.bottom
	}
	e.cy = min(max(e.cy+n, lo), hi)
	e.wrapNext = false
}

func (e *emulator) moveCols(n int) {
	e.cx = min(max(e.cx+n, 0), e.cols-1)
	e.wrapNext = false
}

func (e *emulator) cursorState() savedCursor {
	return savedCursor{e.cx, e.cy, e.wrapNext, e.attr, e.charsets, e.shift, e.origin}
}

func (e *emulator) saveCursor() { e.buf.saved = e.cursorState() }

func (e *emulator) restoreCursor() {
	s := e.buf.saved
	e.cx, e.cy = min(s.cx, e.cols-1), min(s.cy, e.rows-1)
	e.wrapNext, e.attr, e.charsets, e.shift, e.origin = s.wrapNext, s.attr, s.charsets, s.shift, s.origin
}

// --------------------
// Erasing, inserting, deleting
// --------------------

// eraseCells blanks the columns from..to-1 of row y. Erasing up to the edge
// also drops what is kept beyond it.
func (e *emulator) eraseCells(y, from, to int) {
	line := e.buf.lines[y]
	from, to = max(from, 0), min(to, e.cols)
	if from >= to {
		return
	}
	e.splitWide(line, from)
	e.splitWide(line, to)
	b := blankCell(e.attr)
	for x := from; x < to; x++ {
		line[x] = b
	}
	if to == e.cols {
		e.buf.lines[y] = line[:e.cols]
	}
}

func (e *emulator) eraseLine(mode int) {
	switch mode {
	case 0:
		e.eraseCells(e.cy, e.cx, e.cols)
	case 1:
		e.eraseCells(e.cy, 0, e.cx+1)
	case 2:
		e.eraseCells(e.cy, 0, e.cols)
	}
	e.wrapNext = false
}

func (e *emulator) eraseDisplay(mode int) {
	from, to := 0, e.rows
	switch mode {
	case 0:
		e.eraseLine(0)
		from = e.cy + 1
	case 1:
		e.eraseLine(1)
		to = e.cy
	case 2:
	case 3:
		e.scrollback, e.view = nil, 0
		return
	default:
		return
	}
	for y := from; y < to; y++ {
		e.eraseCells(y, 0, e.cols)
	}
	e.wrapNext = false
}

// cutLine drops what line y keeps beyond the edge of the screen, and returns
// the line.
func (e *emulator) cutLine(y int) []cell {
	line := e.buf.lines[y]
	e.splitWide(line, e.cols)
	line = line[:e.cols]
	e.buf.lines[y] = line
	return line
}

func (e *emulator) insertBlanks(n int) {
	line := e.cutLine(e.cy)
	n = min(n, e.cols-e.cx)
	e.splitWide(line, e.cx)
	e.splitWide(line, e.cols-n)
	copy(line[e.cx+n:], line[e.cx:e.cols-n])
	b := blankCell(e.attr)
	for x := e.cx; x < e.cx+n; x++ {
		line[x] = b
	}
	e.wrapNext = false
}

func (e *emulator) deleteChars(n int) {
	line := e.cutLine(e.cy)
	n = min(n, e.cols-e.cx)
	e.splitWide(line, e.cx)
	e.splitWide(line, e.cx+n)
	copy(line[e.cx:], line[e.cx+n:])
	b := blankCell(e.attr)
	for x := e.cols - n; x < e.cols; x++ {
		line[x] = b
	}
	e.wrapNext = false
}

func (e *emulator) insertLines(n int) {
	if e.cy < e.top || e.cy > e.bottom {
		return
	}
	e.scrollDown(e.cy, e.bottom, n)
	e.cx, e.wrapNext = 0, false
}

func (e *emulator) deleteLines(n int) {
	if e.cy < e.top || e.cy > e.bottom {
		return
	}
	// Not scrollUp of the whole screen: deleted lines are not history.
	lines := e.buf.lines
	n = min(n, e.bottom-e.cy+1)
	gone := slices.Clone(lines[e.cy : e.cy+n])
	copy(lines[e.cy:], lines[e.cy+n:e.bottom+1])
	for i, line := range gone {
		lines[e.bottom-n+1+i] = e.cleared(line)
	}
	e.cx, e.wrapNext = 0, false
}

// alignmentTest is DECALN: the screen full of E.
func (e *emulator) alignmentTest() {
	e.top, e.bottom = 0, e.rows-1
	for _, line := range e.buf.lines {
		for x := range line {
			line[x] = cell{ch: 'E', width: 1}
		}
	}
	e.moveTo(0, 0)
}

// --------------------
// Modes
// --------------------

func (e *emulator) setScrollRegion(top, bottom int) {
	if bottom <= 0 || bottom > e.rows {
		bottom = e.rows
	}
	top = max(top, 1)
	if top >= bottom {
		return
	}
	e.top, e.bottom = top-1, bottom-1
	e.moveTo(0, 0)
}

// useAlt switches to the alternate screen (vim, less, top) or back.
func (e *emulator) useAlt(on bool) {
	next := &e.main
	if on {
		next = &e.alt
	}
	if next == e.buf {
		return
	}
	e.buf = next
	e.view = 0
	if !on {
		// A program that was killed did not put its scroll region back: the
		// shell must not stay in it.
		e.top, e.bottom = 0, e.rows-1
	}
}

func (e *emulator) clearAlt() {
	for i, line := range e.alt.lines {
		e.alt.lines[i] = e.cleared(line)
	}
}

func (e *emulator) setPrivateMode(mode int, on bool) {
	switch mode {
	case 1:
		e.appCursor = on
	case 5:
		e.reverseScreen = on
	case 6:
		e.origin = on
		e.moveTo(0, 0)
	case 7:
		e.autowrap = on
		e.wrapNext = false
	case 25:
		e.hideCursor = !on
	case 47:
		e.useAlt(on)
	case 1047:
		if !on && e.buf == &e.alt {
			e.clearAlt()
		}
		e.useAlt(on)
	case 1048:
		if on {
			e.saveCursor()
		} else {
			e.restoreCursor()
		}
	case 1049:
		switch {
		case on && e.buf == &e.main:
			e.saveCursor()
			e.useAlt(true)
			e.clearAlt()
		case !on && e.buf == &e.alt:
			e.useAlt(false)
			e.restoreCursor()
		}
	case 2004:
		e.bracketedPaste = on
	}
}

// privateMode is the answer of DECRQM: 1 set, 2 reset, 0 not known.
func (e *emulator) privateMode(mode int) int {
	var on bool
	switch mode {
	case 1:
		on = e.appCursor
	case 5:
		on = e.reverseScreen
	case 6:
		on = e.origin
	case 7:
		on = e.autowrap
	case 25:
		on = !e.hideCursor
	case 47, 1047, 1049:
		on = e.buf == &e.alt
	case 2004:
		on = e.bracketedPaste
	default:
		return 0
	}
	if on {
		return 1
	}
	return 2
}

func (e *emulator) setMode(mode int, on bool) {
	switch mode {
	case 4:
		e.insert = on
	case 20:
		e.newlineMode = on
	}
}
