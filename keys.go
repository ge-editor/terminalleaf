package terminalleaf

import (
	"fmt"

	"github.com/gdamore/tcell/v3"
)

// encodeKey returns the bytes xterm sends for ev (the terminfo entry
// xterm-256color, which is what TERM says). appCursor is the application mode
// of the cursor keys (DECCKM), which vim, less and readline turn on. It
// returns nil for a key that has none.
//
// The text the IME gives comes as keys that carry the characters
// (ev.Str()), and is sent as it is.
func encodeKey(ev tcell.EventKey, appCursor bool) []byte {
	if !ev.Pressed() {
		return nil
	}
	key, mod := ev.Key(), ev.Modifiers()
	alt := mod&(tcell.ModAlt|tcell.ModMeta) != 0
	meta := func(s string) []byte {
		if alt {
			return []byte("\x1b" + s)
		}
		return []byte(s)
	}

	switch key {
	case tcell.KeyEnter:
		return meta("\r")
	case tcell.KeyTab:
		return meta("\t")
	case tcell.KeyBacktab:
		return []byte("\x1b[Z")
	case tcell.KeyEsc:
		return meta("\x1b")
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		if mod&tcell.ModCtrl != 0 {
			return meta("\b")
		}
		return meta("\x7f")
	case tcell.KeyRune:
		s := ev.Str()
		if mod&tcell.ModCtrl != 0 && len(s) == 1 {
			if c, ok := ctrlByte(s[0]); ok {
				return meta(string(rune(c)))
			}
		}
		if s == "" {
			return nil
		}
		return meta(s)
	}
	if key >= tcell.KeyCtrlA && key <= tcell.KeyCtrlZ {
		return meta(string(rune(key - tcell.KeyCtrlA + 1)))
	}

	// 1 + shift, alt and ctrl, the modifier parameter of xterm.
	m := 1
	if mod&tcell.ModShift != 0 {
		m++
	}
	if alt {
		m += 2
	}
	if mod&tcell.ModCtrl != 0 {
		m += 4
	}

	if c, ok := letterKeys[key]; ok {
		switch {
		case m > 1:
			return fmt.Appendf(nil, "\x1b[1;%d%c", m, c)
		case appCursor || c >= 'P': // F1 to F4 have this form always
			return []byte{0x1b, 'O', c}
		}
		return []byte{0x1b, '[', c}
	}
	// F13 to F24 are the shifted F1 to F12.
	if key >= tcell.KeyF13 && key <= tcell.KeyF24 {
		return encodeKey(*tcell.NewEventKey(key-tcell.KeyF13+tcell.KeyF1, "", mod|tcell.ModShift), appCursor)
	}
	if n, ok := tildeKeys[key]; ok {
		if m > 1 {
			return fmt.Appendf(nil, "\x1b[%d;%d~", n, m)
		}
		return fmt.Appendf(nil, "\x1b[%d~", n)
	}
	return nil
}

// ctrlByte is the control character of Ctrl and the ASCII character c.
func ctrlByte(c byte) (byte, bool) {
	switch {
	case c >= 'a' && c <= 'z', c >= '@' && c <= '_':
		return c & 0x1f, true
	case c == ' ', c == '`':
		return 0, true
	case c == '~':
		return 0x1e, true
	case c == '/':
		return 0x1f, true
	case c == '?':
		return 0x7f, true
	}
	return 0, false
}

var letterKeys = map[tcell.Key]byte{
	tcell.KeyUp:    'A',
	tcell.KeyDown:  'B',
	tcell.KeyRight: 'C',
	tcell.KeyLeft:  'D',
	tcell.KeyEnd:   'F',
	tcell.KeyHome:  'H',
	tcell.KeyF1:    'P',
	tcell.KeyF2:    'Q',
	tcell.KeyF3:    'R',
	tcell.KeyF4:    'S',
}

var tildeKeys = map[tcell.Key]int{
	tcell.KeyInsert: 2,
	tcell.KeyDelete: 3,
	tcell.KeyPgUp:   5,
	tcell.KeyPgDn:   6,
	tcell.KeyF5:     15,
	tcell.KeyF6:     17,
	tcell.KeyF7:     18,
	tcell.KeyF8:     19,
	tcell.KeyF9:     20,
	tcell.KeyF10:    21,
	tcell.KeyF11:    23,
	tcell.KeyF12:    24,
}
