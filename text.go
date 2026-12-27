package terminalleaf

import "strings"

// Text returns the text of the terminal: the scrollback and the main
// screen (not the alternate one, of vim or less), or "" when no shell was
// started.
func (t *TerminalLeaf) Text() string {
	s := t.session
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.emu.text()
}

// text joins the lines that were wrapped at the edge of the screen, and drops
// the blanks at the end of the lines and the blank lines at the end.
func (e *emulator) text() string {
	var out, line strings.Builder
	add := func(cells []cell) {
		wrapped := false
		for _, c := range cells {
			switch {
			case c.width == 0:
			case c.ch != 0:
				line.WriteRune(c.ch)
				line.WriteString(c.comb)
			case c.flags&attrWrapped == 0: // else no room for a wide character
				line.WriteByte(' ')
			}
			if c.flags&attrWrapped != 0 {
				wrapped = true
				break // what follows was added by a resize
			}
		}
		if !wrapped {
			out.WriteString(strings.TrimRight(line.String(), " "))
			out.WriteByte('\n')
			line.Reset()
		}
	}
	for _, l := range e.scrollback {
		add(l)
	}
	for _, l := range e.main.lines {
		add(l)
	}
	out.WriteString(strings.TrimRight(line.String(), " "))
	text := strings.TrimRight(out.String(), "\n")
	if text == "" {
		return ""
	}
	return text + "\n"
}
