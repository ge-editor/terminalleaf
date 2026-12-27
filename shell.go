package terminalleaf

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// shellPath returns the shell to start: $SHELL (%COMSPEC% on Windows), or
// the one every system has when it is not set or cannot be run.
func shellPath() string { return shellPathFor(runtime.GOOS, os.Getenv, exec.LookPath) }

func shellPathFor(goos string, getenv func(string) string, lookPath func(string) (string, error)) string {
	name, fallback := "SHELL", "/bin/sh"
	if goos == "windows" {
		name, fallback = "COMSPEC", "cmd.exe"
	}
	if sh := getenv(name); sh != "" {
		if p, err := lookPath(sh); err == nil {
			return p
		}
	}
	return fallback
}

// shellEnv is env (the environment of ge) for a program in the terminal of
// ge: what describes the terminal ge itself runs in is taken out.
func shellEnv(env []string) []string {
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch name {
		case "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "TERMCAP",
			"LINES", "COLUMNS", "VTE_VERSION", "WINDOWID",
			"TMUX", "TMUX_PANE", "STY",
			"KITTY_WINDOW_ID", "KITTY_PID", "KITTY_PUBLIC_KEY", "KITTY_INSTALLATION_DIR",
			"WEZTERM_PANE", "WEZTERM_UNIX_SOCKET", "ALACRITTY_WINDOW_ID":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=ge")
}
