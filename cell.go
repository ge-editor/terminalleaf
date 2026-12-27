package terminalleaf

import (
	"unicode"

	"golang.org/x/text/width"
)

// color is a color of a cell: the default one (0), an entry of the palette
// of 256 colors, or a 24-bit color.
type color uint32

const (
	colorDefault color = 0
	colorPalette color = 1 << 24 // | index
	colorRGB     color = 2 << 24 // | 0xRRGGBB
	colorKind    color = 0xff << 24
)

func paletteColor(i int) color { return colorPalette | color(i&0xff) }
func rgbColor(r, g, b int) color {
	return colorRGB | color(r&0xff)<<16 | color(g&0xff)<<8 | color(b&0xff)
}
func (c color) kind() color        { return c & colorKind }
func (c color) index() int         { return int(c & 0xff) }
func (c color) rgb() (r, g, b int) { return int(c >> 16 & 0xff), int(c >> 8 & 0xff), int(c & 0xff) }

type attrFlag uint16

const (
	attrBold attrFlag = 1 << iota
	attrDim
	attrItalic
	attrBlink
	attrReverse
	attrInvisible
	attrStrike

	// attrWrapped is not drawn: the line goes on in the next one (autowrap).
	attrWrapped
)

// underline styles, the numbers of SGR 4:n.
const (
	underlineNone uint8 = iota
	underlineSingle
	underlineDouble
	underlineCurly
	underlineDotted
	underlineDashed
)

// attr is how a cell is drawn (SGR).
type attr struct {
	fg, bg, ul color // ul: the color of the underline
	flags      attrFlag
	underline  uint8
}

// cell is one column of the screen. A wide character is a cell of width 2
// followed by one of width 0.
type cell struct {
	ch    rune // 0: blank
	width uint8
	comb  string // combining characters
	attr
}

// maxCombining limits the bytes of the combining characters of a cell: a
// program can send any number of them.
const maxCombining = 32

func blankCell(a attr) cell {
	// An erased cell has the background color only (the "bce" of terminfo).
	return cell{width: 1, attr: attr{bg: a.bg}}
}

// runeWidth is the number of columns of r as the programs in the terminal
// count it (wcwidth of libc). It is not utils.RuneWidth: that one takes the
// East Asian ambiguous characters as wide, and the box drawing characters are
// among them, so every frame a program draws would be broken.
func runeWidth(r rune) int {
	if r < 0x7f {
		return 1
	}
	switch {
	case r == 0xad: // soft hyphen
		return 1
	case r >= 0x1160 && r <= 0x11ff, // Hangul vowels and finals: joined to the initial
		unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func stringWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}
