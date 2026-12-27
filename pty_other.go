//go:build !linux

package terminalleaf

// The pseudo terminals of the other systems (macOS: /dev/ptmx with other
// ioctls; Windows: ConPTY) are not written yet. The leaf type exists there
// all the same, so that a workspace file with a terminal can be read.
func startPTY(ptyOptions) (ptyProcess, error) { return nil, errUnsupported }
