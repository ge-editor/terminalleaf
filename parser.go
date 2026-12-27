package terminalleaf

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ge-editor/theme"
)

// parser splits the output of a program into text, control characters and
// escape sequences. A sequence, or a UTF-8 character, may be cut anywhere:
// the state is kept from one write to the next.
type parser struct {
	state parserState
	utf8  []byte // the start of a character
	seq   []byte // the parameters and intermediates of a sequence, or a string
	drop  bool   // the sequence is too long: read to its end, and do nothing
}

type parserState uint8

const (
	stGround   parserState = iota
	stEscape               // ESC
	stEscInter             // ESC and intermediates: ESC ( B
	stCSI                  // ESC [
	stOSC                  // ESC ]
	stString               // ESC P, ESC _, ESC ^, ESC X: read and dropped
	stOSCEsc               // ESC in an OSC: the \ of ST follows
	stStringEsc
)

const (
	maxCSI   = 256
	maxOSC   = 4096
	maxParam = 9999
	maxTitle = 200
)

// write takes the output of the program.
func (e *emulator) write(data []byte) {
	for _, b := range data {
		e.feed(b)
	}
}

func (e *emulator) feed(b byte) {
	p := &e.parser

	if len(p.utf8) > 0 {
		if b&0xc0 == 0x80 {
			p.utf8 = append(p.utf8, b)
			if utf8.FullRune(p.utf8) {
				r, n := utf8.DecodeRune(p.utf8)
				extra := len(p.utf8) - n
				p.utf8 = p.utf8[:0]
				for e.print(r); extra > 0; extra-- {
					e.print(utf8.RuneError)
				}
			}
			return
		}
		p.utf8 = p.utf8[:0]
		e.print(utf8.RuneError)
	}

	switch p.state {
	case stOSC, stString:
		switch {
		case b == 0x1b:
			if p.state == stOSC {
				p.state = stOSCEsc
			} else {
				p.state = stStringEsc
			}
		case b == 0x07 && p.state == stOSC:
			e.endOSC()
		case b == 0x18 || b == 0x1a:
			p.state = stGround
		case p.state == stOSC:
			p.add(b, maxOSC)
		}
		return
	case stOSCEsc, stStringEsc:
		if p.state == stOSCEsc {
			e.endOSC()
		}
		p.state = stGround
		if b == '\\' {
			return
		}
		p.begin(stEscape) // not ST: a new sequence
	}

	if b < 0x20 {
		e.control(b)
		return
	}

	switch p.state {
	case stGround:
		switch {
		case b == 0x7f:
		case b < utf8.RuneSelf:
			e.print(rune(b))
		case utf8.FullRune([]byte{b}): // not the start of a character
			e.print(utf8.RuneError)
		default:
			p.utf8 = append(p.utf8, b)
		}
	case stEscape, stEscInter:
		if b < 0x30 {
			p.state = stEscInter
			p.add(b, maxCSI)
			return
		}
		e.escape(b)
	case stCSI:
		switch {
		case b < 0x40:
			p.add(b, maxCSI)
		case b < 0x7f:
			p.state = stGround
			if !p.drop {
				e.csi(b)
			}
		}
	}
}

func (p *parser) begin(s parserState) {
	p.state = s
	p.seq = p.seq[:0]
	p.drop = false
}

func (p *parser) add(b byte, limit int) {
	if len(p.seq) >= limit {
		p.drop = true
		return
	}
	p.seq = append(p.seq, b)
}

// control runs a control character; it may come in the middle of a sequence.
func (e *emulator) control(b byte) {
	switch b {
	case '\b':
		e.backspace()
	case '\t':
		e.tab(1)
	case '\n', '\v', '\f':
		if e.newlineMode {
			e.cx = 0
		}
		e.lineFeed()
		e.wrapNext = false
	case '\r':
		e.carriageReturn()
	case 0x0e: // SO
		e.shift = 1
	case 0x0f: // SI
		e.shift = 0
	case 0x18, 0x1a: // CAN, SUB
		e.parser.state = stGround
	case 0x1b:
		e.parser.begin(stEscape)
	}
}

func (e *emulator) escape(b byte) {
	p := &e.parser
	inter := byte(0)
	if len(p.seq) > 0 {
		inter = p.seq[0]
	}
	p.state = stGround
	switch inter {
	case 0:
	case '(':
		e.charsets[0] = b
		return
	case ')':
		e.charsets[1] = b
		return
	case '#':
		if b == '8' {
			e.alignmentTest()
		}
		return
	default:
		return
	}

	switch b {
	case '[':
		p.begin(stCSI)
	case ']':
		p.begin(stOSC)
	case 'P', '_', '^', 'X':
		p.begin(stString)
	case '7':
		e.saveCursor()
	case '8':
		e.restoreCursor()
	case 'D':
		e.lineFeed()
		e.wrapNext = false
	case 'E':
		e.carriageReturn()
		e.lineFeed()
	case 'H':
		e.tabs[e.cx] = true
	case 'M':
		e.reverseIndex()
	case 'c':
		e.reset()
	case '=':
		e.appKeypad = true
	case '>':
		e.appKeypad = false
	}
}

// csiParams are the parameters of a CSI sequence. A parameter that was not
// given is -1. Sub-parameters (4:3) are kept with their parameter.
type csiParams [][]int

func parseParams(s []byte) csiParams {
	var ps csiParams
	for _, f := range bytes.Split(s, []byte{';'}) {
		var sub []int
		for _, v := range bytes.Split(f, []byte{':'}) {
			n := -1
			for _, c := range v {
				if c < '0' || c > '9' {
					continue
				}
				n = min(max(n, 0)*10+int(c-'0'), maxParam)
			}
			sub = append(sub, n)
		}
		ps = append(ps, sub)
	}
	return ps
}

// get returns the parameter i, or def when it is missing.
func (ps csiParams) get(i, def int) int {
	if i >= len(ps) || ps[i][0] < 0 {
		return def
	}
	return ps[i][0]
}

// count is get for a number of times: 0 means 1.
func (ps csiParams) count(i int) int { return max(ps.get(i, 1), 1) }

func (e *emulator) csi(final byte) {
	seq := e.parser.seq
	var private byte
	if len(seq) > 0 && seq[0] >= '<' && seq[0] <= '?' {
		private, seq = seq[0], seq[1:]
	}
	var inter byte
	if i := bytes.IndexFunc(seq, func(r rune) bool { return r < 0x30 }); i >= 0 {
		inter, seq = seq[i], seq[:i]
	}
	ps := parseParams(seq)

	switch {
	case inter == '$' && final == 'p':
		if private == '?' {
			m := ps.get(0, 0)
			e.replyf("\x1b[?%d;%d$y", m, e.privateMode(m))
		}
		return
	case inter == '!' && final == 'p':
		e.softReset()
		return
	case inter != 0:
		return // the cursor shape (SP q) and others
	case private == '?':
		switch final {
		case 'h', 'l':
			for i := range ps {
				e.setPrivateMode(ps.get(i, 0), final == 'h')
			}
		case 'J':
			e.eraseDisplay(ps.get(0, 0))
		case 'K':
			e.eraseLine(ps.get(0, 0))
		case 'n':
			if ps.get(0, 0) == 6 {
				e.replyf("\x1b[?%d;%dR", e.reportRow(), e.cx+1)
			}
		}
		return
	case private == '>':
		if final == 'c' {
			e.replyf("\x1b[>1;10;0c")
		}
		return // not SGR: CSI > 4 ; 2 m is "modify other keys"
	case private != 0:
		return
	}

	n := ps.count(0)
	switch final {
	case '@':
		e.insertBlanks(n)
	case 'A':
		e.moveRows(-n)
	case 'B', 'e':
		e.moveRows(n)
	case 'C', 'a':
		e.moveCols(n)
	case 'D':
		e.moveCols(-n)
	case 'E':
		e.moveRows(n)
		e.cx = 0
	case 'F':
		e.moveRows(-n)
		e.cx = 0
	case 'G', '`':
		e.cx = min(n, e.cols) - 1
		e.wrapNext = false
	case 'H', 'f':
		e.moveTo(ps.count(1)-1, n-1)
	case 'I':
		e.tab(min(n, e.cols))
	case 'J':
		e.eraseDisplay(ps.get(0, 0))
	case 'K':
		e.eraseLine(ps.get(0, 0))
	case 'L':
		e.insertLines(n)
	case 'M':
		e.deleteLines(n)
	case 'P':
		e.deleteChars(n)
	case 'S':
		e.scrollUp(e.top, e.bottom, n)
	case 'T':
		e.scrollDown(e.top, e.bottom, n)
	case 'X':
		e.eraseCells(e.cy, e.cx, e.cx+n)
		e.wrapNext = false
	case 'Z':
		e.tab(-min(n, e.cols))
	case 'b':
		if e.last != 0 {
			for range min(n, e.cols*e.rows) {
				e.print(e.last)
			}
		}
	case 'c':
		if ps.get(0, 0) == 0 {
			e.replyf("\x1b[?62;22c") // VT220 with colors
		}
	case 'd':
		e.moveTo(e.cx, n-1)
	case 'g':
		switch ps.get(0, 0) {
		case 0:
			e.tabs[e.cx] = false
		case 3:
			clear(e.tabs)
		}
	case 'h', 'l':
		for i := range ps {
			e.setMode(ps.get(i, 0), final == 'h')
		}
	case 'm':
		e.sgr(ps)
	case 'n':
		switch ps.get(0, 0) {
		case 5:
			e.replyf("\x1b[0n")
		case 6:
			e.replyf("\x1b[%d;%dR", e.reportRow(), e.cx+1)
		}
	case 'r':
		e.setScrollRegion(ps.get(0, 1), ps.get(1, 0))
	case 's':
		e.saveCursor()
	case 'u':
		e.restoreCursor()
	}
}

func (e *emulator) reportRow() int {
	if e.origin {
		return e.cy - e.top + 1
	}
	return e.cy + 1
}

func (e *emulator) replyf(format string, args ...any) {
	e.reply(fmt.Appendf(nil, format, args...))
}

// sgr sets the colors and attributes of the text that follows.
func (e *emulator) sgr(ps csiParams) {
	a := &e.attr
	for i := 0; i < len(ps); i++ {
		switch v := ps.get(i, 0); {
		case v == 0:
			*a = attr{}
		case v == 1:
			a.flags |= attrBold
		case v == 2:
			a.flags |= attrDim
		case v == 3:
			a.flags |= attrItalic
		case v == 4:
			a.underline = underlineSingle
			if len(ps[i]) > 1 && ps[i][1] >= 0 && ps[i][1] <= int(underlineDashed) {
				a.underline = uint8(ps[i][1])
			}
		case v == 5 || v == 6:
			a.flags |= attrBlink
		case v == 7:
			a.flags |= attrReverse
		case v == 8:
			a.flags |= attrInvisible
		case v == 9:
			a.flags |= attrStrike
		case v == 21:
			a.underline = underlineDouble
		case v == 22:
			a.flags &^= attrBold | attrDim
		case v == 23:
			a.flags &^= attrItalic
		case v == 24:
			a.underline = underlineNone
		case v == 25:
			a.flags &^= attrBlink
		case v == 27:
			a.flags &^= attrReverse
		case v == 28:
			a.flags &^= attrInvisible
		case v == 29:
			a.flags &^= attrStrike
		case v >= 30 && v <= 37:
			a.fg = paletteColor(v - 30)
		case v == 39:
			a.fg = colorDefault
		case v >= 40 && v <= 47:
			a.bg = paletteColor(v - 40)
		case v == 49:
			a.bg = colorDefault
		case v == 59:
			a.ul = colorDefault
		case v >= 90 && v <= 97:
			a.fg = paletteColor(v - 90 + 8)
		case v >= 100 && v <= 107:
			a.bg = paletteColor(v - 100 + 8)
		case v == 38 || v == 48 || v == 58:
			c, used, ok := extendedColor(ps[i:])
			i += used
			if !ok {
				continue
			}
			switch v {
			case 38:
				a.fg = c
			case 48:
				a.bg = c
			case 58:
				a.ul = c
			}
		}
	}
}

// extendedColor reads the color of 38, 48 or 58: 38;5;n and 38;2;r;g;b, or
// the same with colons (38:5:n, 38:2:r:g:b, 38:2:space:r:g:b). used is the
// number of parameters after the first one that belong to it.
func extendedColor(ps csiParams) (c color, used int, ok bool) {
	v := ps[0][1:]
	if len(v) == 0 {
		// The parameters that follow; a color cut short takes them all.
		switch ps.get(1, -1) {
		case 5:
			used = 2
		case 2:
			used = 4
		default:
			return 0, 1, false
		}
		if len(ps) <= used {
			return 0, len(ps), false
		}
		for i := 1; i <= used; i++ {
			v = append(v, ps.get(i, 0))
		}
	}
	for i := range v {
		v[i] = min(max(v[i], 0), 255)
	}
	switch {
	case v[0] == 5 && len(v) >= 2:
		return paletteColor(v[1]), used, true
	case v[0] == 2 && len(v) >= 4:
		v = v[len(v)-3:]
		return rgbColor(v[0], v[1], v[2]), used, true
	}
	return 0, used, false
}

// endOSC runs an operating system command: the title, and the queries of the
// default colors (vim chooses a light or a dark scheme by the answer). The
// others are dropped; the clipboard (52) on purpose: what a program
// prints must not reach it.
func (e *emulator) endOSC() {
	p := &e.parser
	p.state = stGround
	if p.drop {
		return
	}
	cmd, arg, _ := strings.Cut(string(p.seq), ";")
	n, err := strconv.Atoi(cmd)
	if err != nil {
		return
	}
	switch n {
	case 0, 2:
		e.title = cleanTitle(arg)
	case 10, 12:
		if arg == "?" {
			e.replyColor(n, theme.DefaultColorForegroundRed, theme.DefaultColorForegroundGreen, theme.DefaultColorForegroundBlue)
		}
	case 11:
		if arg == "?" {
			e.replyColor(n, theme.DefaultColorBackgroundRed, theme.DefaultColorBackgroundGreen, theme.DefaultColorBackgroundBlue)
		}
	}
}

func (e *emulator) replyColor(n, r, g, b int) {
	e.replyf("\x1b]%d;rgb:%02x%02x/%02x%02x/%02x%02x\x1b\\", n, r, r, g, g, b, b)
}

func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxTitle {
		s = string(r[:maxTitle])
	}
	return s
}
