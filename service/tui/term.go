package tui

import (
	"os"
	"syscall"
	"unsafe"
)

// termState captures the terminal's original termios so raw mode can be undone.
type termState struct {
	fd   int
	orig syscall.Termios
	raw  syscall.Termios
}

// isTerminal reports whether fd is a terminal (as opposed to a pipe, file or
// /dev/null). TCGETS fails with ENOTTY for non-terminals.
func isTerminal(fd int) bool {
	var t syscall.Termios
	return ioctl(fd, syscall.TCGETS, unsafe.Pointer(&t)) == nil
}

// enableRaw switches stdin to raw (non-canonical, no echo) mode.
func enableRaw() (*termState, error) {
	fd := int(os.Stdin.Fd())
	st := &termState{fd: fd}
	if err := ioctl(fd, syscall.TCGETS, unsafe.Pointer(&st.orig)); err != nil {
		return nil, err
	}
	raw := st.orig
	raw.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.INLCR | syscall.IGNCR | syscall.BRKINT | syscall.ISTRIP
	raw.Oflag &^= syscall.OPOST
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := ioctl(fd, syscall.TCSETS, unsafe.Pointer(&raw)); err != nil {
		return nil, err
	}
	st.raw = raw
	return st, nil
}

// setRaw re-applies raw mode (used after temporarily handing the terminal to an
// external editor).
func (s *termState) setRaw() {
	if s == nil {
		return
	}
	_ = ioctl(s.fd, syscall.TCSETS, unsafe.Pointer(&s.raw))
}

// restore returns the terminal to its original mode.
func (s *termState) restore() {
	if s == nil {
		return
	}
	_ = ioctl(s.fd, syscall.TCSETS, unsafe.Pointer(&s.orig))
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

// getSize reports the terminal dimensions (columns, rows).
func getSize() (int, int, error) {
	fd := int(os.Stdout.Fd())
	var ws struct {
		Row, Col, Xpixel, Ypixel uint16
	}
	if err := ioctl(fd, syscall.TIOCGWINSZ, unsafe.Pointer(&ws)); err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}
