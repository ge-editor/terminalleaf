# terminalleaf

`terminalleaf` is a pane of the ge editor that runs a shell: a terminal inside
of the screen of ge, like the integrated terminal of VS Code. Its leaf type is
registered as `terminal`.

It runs `$SHELL` (`/bin/sh` when it is not set or cannot be run) on a pseudo
terminal, in the first directory of the current workspace, or in the working
directory of ge. `TERM` is `xterm-256color`. It uses no cgo.

| OS | |
|---|---|
| Linux | works |
| macOS, BSD, Windows | builds; the pane shows that the terminal is not available. A `startPTY` for the OS is what is missing (`pty_linux.go`, `pty_other.go`) |

## Keys

While a terminal has the focus every key goes to the program in it, `Ctrl+G`,
`Ctrl+X` and `Esc` included, except these (`ge/keyset_terminalleaf.go`):

| Key | Function |
|---|---|
| `F9` | Hide the terminals of this RootTree (their shells keep running) |
| `Shift+F9` | Open another terminal at the right |
| `F7` | Next view |
| `Alt+b` / `Alt+o` / `Alt+u` | Explorer / editor / Mark list of ge; type `Esc b` / `Esc o` / `Esc u` to send them to the program |
| `Shift+PgUp` / `Shift+PgDn` | Scroll back / forward (5000 lines are kept). Typing goes back to the end |
| `F12` | The next key sequence is for ge: `F12 C-x o`, `F12 C-x 0`, `F12 ESC x`, `F12 C-x C-c` ... |
| `F12 e` | Show the text of the terminal in an editor beside it; the shell goes on |
| `F12 C-x k` | Close the terminal and its shell |
| `F12 PgUp` / `F12 PgDn`, `F12 M-v` / `F12 C-v` | Scroll, for a terminal emulator that keeps `Shift+PgUp` for itself |
| `F12 F12` | Send `F12` to the program |

In the other views `F9` shows the terminals, or gives them the focus when
they are shown, or opens the first one.

When the shell ends the pane stays, with the exit code in its mode line:
`Enter` starts a new shell, `q` or `Ctrl+D` closes the pane, and `e` puts an
editor with the text of the terminal in its place.

The text is what `Text` returns: the lines that are kept and the screen,
without the colors, in a new buffer `*terminal-N*` that is not a file until it
is saved (`C-x C-w`). The lines that were wrapped at the edge are joined. The
screen of a full-screen program (vim, less) is not part of it, and tabs have
become spaces.

The keys typed into a terminal are not recorded in a keyboard macro.

## Design

| File | |
|---|---|
| `pty.go`, `pty_linux.go`, `pty_other.go` | The shell on a pseudo terminal, one file for each OS |
| `session.go` | The goroutines between the pty and the emulator, and the end of the shell |
| `emulator.go`, `parser.go`, `cell.go` | The screen (main, alternate, scrollback) and the escape sequences |
| `text.go` | The text of the scrollback and the screen |
| `keys.go` | The bytes of the keys |
| `terminalleaf.go`, `leaftype.go` | The pane (`tree.Leaf`, `tree.LeafType`) |

- The shell starts when the pane gets its size, so the terminals of a RootTree
  that was not displayed yet run nothing. A workspace file keeps the pane; a
  new shell is started when it is displayed.
- The read goroutine changes the emulator under the lock of the session and
  wakes the event loop up with one event until the next draw, however much
  output there is.
- Closing sends SIGHUP to the shell and to the program in the foreground, and
  kills the shell after 0.8 s. `Shutdown` does it for all terminals when ge
  quits. A program that ignores SIGHUP (`nohup`) goes on, as in any terminal.
- The width of the characters is that of `wcwidth` (ambiguous ones are
  narrow), not that of the editor: the programs in the terminal count so.

Not supported: the mouse, bracketed paste (a pasted text of several lines is
run line by line), the cursor shapes, images, and wrapping the lines again
when the width changes. A program cannot write to the clipboard (OSC 52).
