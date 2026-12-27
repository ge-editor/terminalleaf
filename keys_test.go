package terminalleaf

import (
	"testing"

	"github.com/gdamore/tcell/v3"
)

func TestEncodeKey(t *testing.T) {
	const ctrl, alt, shift = tcell.ModCtrl, tcell.ModAlt, tcell.ModShift
	tests := []struct {
		key  tcell.Key
		str  string
		mod  tcell.ModMask
		app  bool
		want string
	}{
		{tcell.KeyRune, "a", 0, false, "a"},
		{tcell.KeyRune, "日本語", 0, false, "日本語"}, // the IME
		{tcell.KeyRune, "x", alt, false, "\x1bx"},
		{tcell.KeyRune, "c", ctrl, false, "\x03"},
		{tcell.KeyCtrlC, "", ctrl, false, "\x03"},
		{tcell.KeyCtrlD, "", ctrl, false, "\x04"},
		{tcell.KeyCtrlR, "", ctrl, false, "\x12"},
		{tcell.KeyCtrlZ, "", ctrl, false, "\x1a"},
		{tcell.KeyCtrlB, "", ctrl | alt, false, "\x1b\x02"},
		{tcell.KeyCtrlH, "", ctrl, false, "\b"},
		{tcell.KeyRune, " ", ctrl, false, "\x00"},
		{tcell.KeyRune, "\\", ctrl, false, "\x1c"},
		{tcell.KeyRune, "_", ctrl, false, "\x1f"},
		{tcell.KeyEnter, "", 0, false, "\r"},
		{tcell.KeyTab, "", 0, false, "\t"},
		{tcell.KeyBacktab, "", 0, false, "\x1b[Z"},
		{tcell.KeyEsc, "", 0, false, "\x1b"},
		{tcell.KeyBackspace, "", 0, false, "\x7f"},
		{tcell.KeyBackspace, "", alt, false, "\x1b\x7f"},
		{tcell.KeyUp, "", 0, false, "\x1b[A"},
		{tcell.KeyUp, "", 0, true, "\x1bOA"},
		{tcell.KeyRight, "", ctrl, true, "\x1b[1;5C"},
		{tcell.KeyHome, "", 0, false, "\x1b[H"},
		{tcell.KeyDelete, "", 0, false, "\x1b[3~"},
		{tcell.KeyPgUp, "", shift, false, "\x1b[5;2~"},
		{tcell.KeyF1, "", 0, false, "\x1bOP"},
		{tcell.KeyF1, "", shift, false, "\x1b[1;2P"},
		{tcell.KeyF13, "", 0, false, "\x1b[1;2P"},
		{tcell.KeyF12, "", 0, false, "\x1b[24~"},
		{tcell.KeyCapsLock, "", 0, false, ""},
	}
	for _, tt := range tests {
		ev := tcell.NewEventKey(tt.key, tt.str, tt.mod)
		if got := string(encodeKey(*ev, tt.app)); got != tt.want {
			t.Errorf("%s app=%v: got %q, want %q", ev.Name(), tt.app, got, tt.want)
		}
	}
}
