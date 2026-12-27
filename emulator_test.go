package terminalleaf

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

func text(line []cell) string {
	var b strings.Builder
	for _, c := range line {
		switch {
		case c.width == 0:
		case c.ch == 0:
			b.WriteByte(' ')
		default:
			b.WriteRune(c.ch)
			b.WriteString(c.comb)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func screenText(e *emulator) string {
	var rows []string
	for y := range e.rows {
		line := e.visibleLine(y)
		rows = append(rows, text(line[:min(len(line), e.cols)]))
	}
	return strings.TrimRight(strings.Join(rows, "\n"), "\n")
}

// check verifies what every function of the emulator relies on.
func check(e *emulator) error {
	if e.cx < 0 || e.cx >= e.cols || e.cy < 0 || e.cy >= e.rows {
		return fmt.Errorf("cursor %d,%d outside of %dx%d", e.cx, e.cy, e.cols, e.rows)
	}
	if e.top < 0 || e.bottom >= e.rows || e.top > e.bottom {
		return fmt.Errorf("scroll region %d-%d of %d", e.top, e.bottom, e.rows)
	}
	if e.view < 0 || e.view > len(e.scrollback) {
		return fmt.Errorf("view %d of %d", e.view, len(e.scrollback))
	}
	for _, b := range []*buffer{&e.main, &e.alt} {
		if len(b.lines) != e.rows {
			return fmt.Errorf("%d lines, want %d", len(b.lines), e.rows)
		}
		seen := map[*cell]bool{}
		for y, line := range b.lines {
			if len(line) < e.cols {
				return fmt.Errorf("line %d has %d cells, want %d", y, len(line), e.cols)
			}
			if seen[&line[0]] {
				return fmt.Errorf("line %d shares its cells with another", y)
			}
			seen[&line[0]] = true
			for x, c := range line {
				if c.width == 0 && (x == 0 || line[x-1].width != 2) {
					return fmt.Errorf("line %d: half a character at %d", y, x)
				}
				if c.width == 2 && (x+1 >= len(line) || line[x+1].width != 0) {
					return fmt.Errorf("line %d: a wide character without its half at %d", y, x)
				}
			}
		}
	}
	return nil
}

func TestScreen(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"text", "ab\r\ncd", "ab\ncd"},
		{"wrap", "1234567890ab", "1234567890\nab"},
		{"wrap is delayed", "1234567890\r\nab", "1234567890\nab"},
		{"no autowrap", "\x1b[?7l1234567890ab", "123456789b"},
		{"backspace", "abc\b\bX", "aXc"},
		{"tab", "a\tb", "a       b"},
		{"tab at the edge", "123456789x\ty", "123456789x\ny"},
		{"back tab", "\x1b[10Gx\x1b[ZY", "        Yx"},
		{"position", "\x1b[2;3Hx", "\n  x"},
		{"position outside", "\x1b[99;99Hx", "\n\n\n         x"},
		{"erase to end of line", "abcdef\x1b[3G\x1b[K", "ab"},
		{"erase to start of line", "abcdef\x1b[3G\x1b[1K", "   def"},
		{"erase below", "a\r\nb\r\nc\x1b[2;1H\x1b[J", "a"},
		{"erase all", "a\r\nb\x1b[2J\x1b[Hc", "c"},
		{"scroll", "1\r\n2\r\n3\r\n4\r\n5", "2\n3\n4\n5"},
		{"scroll region", "1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[3;1H\nX", "1\n3\nX\n4"},
		{"reverse index", "1\r\n2\x1b[H\x1bMX", "X\n1\n2"},
		{"insert lines", "1\r\n2\r\n3\x1b[2H\x1b[L", "1\n\n2\n3"},
		{"delete lines", "1\r\n2\r\n3\x1b[2H\x1b[M", "1\n3"},
		{"insert characters", "abc\x1b[2G\x1b[2@", "a  bc"},
		{"delete characters", "abcd\x1b[2G\x1b[2P", "ad"},
		{"erase characters", "abcd\x1b[2G\x1b[2X", "a  d"},
		{"insert mode", "abc\x1b[G\x1b[4hX\x1b[4l", "Xabc"},
		{"repeat", "a\x1b[3b", "aaaa"},
		{"save and restore", "ab\x1b7\x1b[3Hx\x1b8c", "abc\n\nx"},
		{"line drawing", "\x1b(0qx\x1b(Bq", "─│q"},
		{"title is not text", "\x1b]0;title\x07a\x1b]2;t\x1b\\b", "ab"},
		{"other strings are dropped", "a\x1bP+q544e\x1b\\b\x1b_G\x1b\\c", "abc"},
		{"unknown sequences are dropped", "a\x1b[>4;2mb\x1b[?1000;1006hc\x1b[2 qd", "abcd"},
		{"control inside a sequence", "ab\x1b[\r1Cx", "ax"},
		{"canceled sequence", "a\x1b[31\x18b", "ab"},
		{"wide", "日本語", "日本語"},
		{"wide at the edge", "123456789日", "123456789\n日"},
		{"half of a wide is blanked", "日本\x1b[2Gx", " x本"},
		{"half of a wide is erased", "日本\x1b[2G\x1b[X", "  本"},
		{"combining", "e\u0301か\u3099x", "e\u0301か\u3099x"},
		{"box drawing is narrow", "┌──┐|", "┌──┐|"},
		{"invalid UTF-8", "a\xffb\xe6\x97c", "a\ufffdb\ufffdc"},
		{"alternate screen", "main\x1b[?1049hALT\x1b[?1049l!", "main!"},
		{"alternate screen shown", "main\x1b[?1049hALT", "    ALT"},
		{"alignment test", "\x1b#8\x1b[2;1H\x1b[J", "EEEEEEEEEE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// All at once, and byte by byte: a sequence may be cut anywhere.
			for _, size := range []int{len(tt.in), 1} {
				e := newEmulator(10, 4, nil)
				for i := 0; i < len(tt.in); i += size {
					e.write([]byte(tt.in[i : i+size]))
				}
				if got := screenText(e); got != tt.want {
					t.Errorf("chunks of %d: got %q, want %q", size, got, tt.want)
				}
				if err := check(e); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestSGR(t *testing.T) {
	tests := []struct {
		in   string
		want attr
	}{
		{"31", attr{fg: paletteColor(1)}},
		{"97;104", attr{fg: paletteColor(15), bg: paletteColor(12)}},
		{"38;5;208", attr{fg: paletteColor(208)}},
		{"48;2;1;2;3", attr{bg: rgbColor(1, 2, 3)}},
		{"38:2::1:2:3", attr{fg: rgbColor(1, 2, 3)}},
		{"38:5:9;1", attr{fg: paletteColor(9), flags: attrBold}},
		{"38;2;1;2;3;4", attr{fg: rgbColor(1, 2, 3), underline: underlineSingle}},
		{"38;2;1", attr{}},
		{"1;3;7;22", attr{flags: attrItalic | attrReverse}},
		{"4:3;58;5;1", attr{underline: underlineCurly, ul: paletteColor(1)}},
		{"4;24", attr{}},
		{"31;1;", attr{}},
		{"31;39", attr{}},
	}
	for _, tt := range tests {
		e := newEmulator(10, 2, nil)
		e.write([]byte("\x1b[" + tt.in + "mx"))
		if got := e.main.lines[0][0].attr; got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

// Erased cells take the background color and nothing else.
func TestEraseColor(t *testing.T) {
	e := newEmulator(4, 1, nil)
	e.write([]byte("\x1b[1;4;31;42m\x1b[2J"))
	if got := e.main.lines[0][2]; got != (cell{width: 1, attr: attr{bg: paletteColor(2)}}) {
		t.Fatalf("%+v", got)
	}
}

func TestReplies(t *testing.T) {
	tests := []struct{ in, want string }{
		{"\x1b[2;3H\x1b[6n", "\x1b[2;3R"},
		{"\x1b[5n", "\x1b[0n"},
		{"\x1b[c", "\x1b[?62;22c"},
		{"\x1b[>c", "\x1b[>1;10;0c"},
		{"\x1b[?25$p\x1b[?25l\x1b[?25$p\x1b[?9999$p", "\x1b[?25;1$y\x1b[?25;2$y\x1b[?9999;0$y"},
		{"\x1b]11;?\x1b\\", "\x1b]11;rgb:1e1e/1e1e/1e1e\x1b\\"},
		{"\x1b]0;evil\x07\x1b[21t\x1b]52;c;?\x07", ""}, // the title and the clipboard are not given
	}
	for _, tt := range tests {
		var got strings.Builder
		e := newEmulator(10, 4, func(b []byte) { got.Write(b) })
		e.write([]byte(tt.in))
		if got.String() != tt.want {
			t.Errorf("%q: got %q, want %q", tt.in, got.String(), tt.want)
		}
	}
}

func TestTitle(t *testing.T) {
	e := newEmulator(10, 4, nil)
	e.write([]byte("\x1b]0;日本\x01 a\x07"))
	if e.title != "日本 a" {
		t.Fatalf("%q", e.title)
	}
	e.write([]byte("\x1b]0;" + strings.Repeat("x", maxOSC+10) + "\x07ok"))
	if e.title != "日本 a" || screenText(e) != "ok" {
		t.Fatalf("%q %q", e.title, screenText(e))
	}
}

func TestScrollback(t *testing.T) {
	e := newEmulator(10, 3, nil)
	for i := range 10 {
		fmt.Fprintf(writer{e}, "%d\r\n", i)
	}
	e.scrollView(3)
	if got := screenText(e); got != "5\n6\n7" {
		t.Fatalf("%q", got)
	}
	// New output does not move what the user looks at.
	e.write([]byte("x\r\ny\r\n"))
	if got := screenText(e); got != "5\n6\n7" {
		t.Fatalf("after output: %q", got)
	}
	e.scrollView(-100)
	if got := screenText(e); got != "x\ny" {
		t.Fatalf("at the end: %q", got)
	}
	for i := range 3 * maxScrollback {
		fmt.Fprintf(writer{e}, "%d\r\n", i)
	}
	if n := len(e.scrollback); n < maxScrollback || n > maxScrollback*5/4 {
		t.Fatalf("%d lines", n)
	}
	e.write([]byte("\x1b[3J"))
	if len(e.scrollback) != 0 {
		t.Fatal("not cleared")
	}
}

type writer struct{ e *emulator }

func (w writer) Write(b []byte) (int, error) { w.e.write(b); return len(b), nil }

func TestResize(t *testing.T) {
	e := newEmulator(10, 4, nil)
	e.write([]byte("one\r\ntwo\r\nthree\r\n$ "))

	// Lower: the top goes into the scrollback; the cursor stays on its line.
	e.resize(10, 2)
	if got := screenText(e); got != "three\n$" || e.cy != 1 {
		t.Fatalf("%q, cursor row %d", got, e.cy)
	}
	// And comes back.
	e.resize(10, 5)
	if got := screenText(e); got != "one\ntwo\nthree\n$" || e.cy != 3 {
		t.Fatalf("%q, cursor row %d", got, e.cy)
	}
	// The blank lines below the cursor go first.
	e.resize(10, 4)
	if len(e.scrollback) != 0 {
		t.Fatal("a line was lost to a blank one")
	}
	// Narrower and wider again: the text is kept.
	e.resize(3, 4)
	if got := screenText(e); got != "one\ntwo\nthr\n$" {
		t.Fatalf("%q", got)
	}
	e.resize(10, 4)
	if got := screenText(e); got != "one\ntwo\nthree\n$" {
		t.Fatalf("%q", got)
	}
}

// The size changes while vim runs: the shell's screen is right after it.
func TestResizeOnAlternateScreen(t *testing.T) {
	e := newEmulator(10, 4, nil)
	e.write([]byte("one\r\ntwo\r\n$ \x1b[?1049hvim\x1b[4;1H~"))
	e.resize(10, 2)
	if err := check(e); err != nil {
		t.Fatal(err)
	}
	e.write([]byte("\x1b[?1049lx"))
	if got := screenText(e); got != "two\n$ x" {
		t.Fatalf("%q", got)
	}
}

func FuzzEmulator(f *testing.F) {
	f.Add([]byte("日\x1b[2G\x1b[3@\x1b[2;3r\x1bM\x1b[?1049h\x1b[L\x1b[5P"), uint8(5), uint8(3))
	f.Add([]byte("\x1b[4h日本\x1b[99b\x1b[?6h\x1b[9;9H\x1b#8\x1bc"), uint8(1), uint8(1))
	f.Add([]byte("\x1b7\x1b[?47h\x1b8\x1b[3g\t\x1b[Z\x1b[1;2;3;4;5m\x1b[38;5m"), uint8(20), uint8(2))
	f.Fuzz(func(t *testing.T, data []byte, w, h uint8) {
		e := newEmulator(10, 4, nil)
		third := len(data) / 3
		for i, part := range [][]byte{data[:third], data[third : 2*third], data[2*third:]} {
			e.write(part)
			if err := check(e); err != nil {
				t.Fatalf("part %d: %v", i, err)
			}
			if i == 0 {
				e.resize(int(w%24), int(h%12))
			} else if i == 1 {
				e.scrollView(3)
				e.resize(12, 5)
			}
			if err := check(e); err != nil {
				t.Fatalf("part %d, resized: %v", i, err)
			}
			for y := range e.rows {
				e.visibleLine(y)
			}
		}
	})
}

// randomSequences returns n random but valid pieces of output.
func randomSequences(r *rand.Rand, n int, finals string) string {
	texts := []string{"a", "xyz", "日", "本語", "\r", "\n", "\b", "\t", "\r\n", "\x1bM", "\x1bD", "\x1bE", "\x1b7", "\x1b8", "e\u0301", "0123456789"}
	var b strings.Builder
	for range n {
		if r.IntN(2) == 0 {
			b.WriteString(texts[r.IntN(len(texts))])
			continue
		}
		final := finals[r.IntN(len(finals))]
		switch final {
		case 'J', 'K':
			fmt.Fprintf(&b, "\x1b[%d%c", r.IntN(3), final)
		case 'r':
			top := 1 + r.IntN(4)
			fmt.Fprintf(&b, "\x1b[%d;%dr", top, top+1+r.IntN(3))
		case 'h', 'l':
			modes := []string{"4", "?7", "?6", "?1049", "?47"}
			fmt.Fprintf(&b, "\x1b[%s%c", modes[r.IntN(len(modes))], final)
		case 'm':
			fmt.Fprintf(&b, "\x1b[%dm", r.IntN(108))
		default:
			fmt.Fprintf(&b, "\x1b[%d;%d%c", r.IntN(9), r.IntN(14), final)
		}
	}
	return b.String()
}

func TestRandomSequences(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 20000 {
		e := newEmulator(1+r.IntN(14), 1+r.IntN(8), nil)
		var log []string
		for range 4 {
			in := randomSequences(r, 12, "@ABCDEFGHIJKLMPSTXZ`abdefgrsuhlm")
			log = append(log, fmt.Sprintf("%q", in))
			e.write([]byte(in))
			if err := check(e); err != nil {
				t.Fatalf("%d: %v\n%s", i, err, strings.Join(log, "\n"))
			}
			w, h := r.IntN(16), r.IntN(9)
			log = append(log, fmt.Sprintf("resize %d %d", w, h))
			e.resize(w, h)
			if err := check(e); err != nil {
				t.Fatalf("%d: %v\n%s", i, err, strings.Join(log, "\n"))
			}
		}
	}
}
