package terminalleaf

import (
	"errors"
	"slices"
	"testing"
)

func TestShellPath(t *testing.T) {
	look := func(s string) (string, error) {
		if s == "/gone" {
			return "", errors.New("not found")
		}
		return s, nil
	}
	tests := []struct{ goos, name, value, want string }{
		{"linux", "SHELL", "/bin/zsh", "/bin/zsh"},
		{"linux", "SHELL", "", "/bin/sh"},
		{"linux", "SHELL", "/gone", "/bin/sh"},
		{"windows", "COMSPEC", `C:\cmd.exe`, `C:\cmd.exe`},
		{"windows", "SHELL", "/bin/bash", "cmd.exe"},
	}
	for _, tt := range tests {
		getenv := func(n string) string {
			if n == tt.name {
				return tt.value
			}
			return ""
		}
		if got := shellPathFor(tt.goos, getenv, look); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}

func TestShellEnv(t *testing.T) {
	got := shellEnv([]string{"HOME=/h", "TERM=tmux", "TMUX=/tmp/x", "LINES=3"})
	want := []string{"HOME=/h", "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=ge"}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}
