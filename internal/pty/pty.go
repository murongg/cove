// Package pty runs interactive processes in pseudo-terminals using pure Go
// (CGO_ENABLED=0): /dev/ptmx on macOS and Linux, ConPTY on Windows.
package pty

import (
	"errors"
	"io"
	"os"
	"runtime"
	"sync"
)

// ErrClosed is returned by Write after the PTY has been closed.
var ErrClosed = errors.New("pty: closed")

// ErrUnsupported is returned on platforms without a pure-Go PTY backend.
var ErrUnsupported = errors.New("pty: unsupported platform")

// Session is the interface implemented by a live PTY (and synthetic test doubles).
type Session interface {
	io.ReadWriteCloser
	Resize(cols, rows, width, height int) error
	Kill() error
	Exited() <-chan struct{}
	ExitCode() int
}

// Options describes a process to launch inside a pseudo-terminal.
type Options struct {
	Path          string
	Args          []string
	Dir           string
	Env           []string
	Cols, Rows    int
	Width, Height int
}

// DefaultShell returns the user's interactive login shell command for the host OS.
func DefaultShell() (path string, args []string) {
	if runtime.GOOS == "windows" {
		if pwsh := os.Getenv("COMSPEC"); pwsh != "" {
			return pwsh, []string{pwsh}
		}
		return "powershell.exe", []string{"powershell.exe"}
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		if runtime.GOOS == "darwin" {
			sh = "/bin/zsh"
		} else {
			sh = "/bin/sh"
		}
	}
	base := sh
	for i := len(sh) - 1; i >= 0; i-- {
		if sh[i] == '/' {
			base = sh[i+1:]
			break
		}
	}
	return sh, []string{"-" + base}
}

// DefaultEnv ensures TERM, COLORTERM, and LANG are set for interactive shells.
func DefaultEnv(extra []string) []string {
	env := append([]string{}, os.Environ()...)
	hasTerm, hasColor, hasLang := false, false, false
	for _, kv := range env {
		switch {
		case len(kv) >= 5 && kv[:5] == "TERM=":
			hasTerm = true
		case len(kv) >= 10 && kv[:10] == "COLORTERM=":
			hasColor = true
		case len(kv) >= 5 && kv[:5] == "LANG=":
			hasLang = true
		}
	}
	if !hasTerm {
		env = append(env, "TERM=xterm-256color")
	}
	if !hasColor {
		env = append(env, "COLORTERM=truecolor")
	}
	if !hasLang {
		env = append(env, "LANG=en_US.UTF-8")
	}
	return append(env, extra...)
}

// PTY is a running process attached to a pseudo-terminal.
type PTY struct {
	sys
	mu      sync.Mutex
	code    int
	waitErr error
	exited  chan struct{}
}

// Start spawns a process in a new pseudo-terminal.
func Start(o Options) (*PTY, error) {
	if o.Cols <= 0 || o.Rows <= 0 {
		o.Cols, o.Rows = 80, 24
	}
	if o.Path == "" {
		o.Path, o.Args = DefaultShell()
	} else if len(o.Args) == 0 {
		o.Args = []string{o.Path}
	}
	p := &PTY{exited: make(chan struct{})}
	if err := p.start(o); err != nil {
		return nil, err
	}
	go func() {
		code, err := p.wait()
		p.mu.Lock()
		p.code = code
		p.waitErr = err
		p.mu.Unlock()
		close(p.exited)
	}()
	return p, nil
}

// Exited returns a channel closed once the child process exits.
func (p *PTY) Exited() <-chan struct{} { return p.exited }

// ExitCode returns the process exit code (0 until exited).
func (p *PTY) ExitCode() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code
}

// Wait blocks until the process exits and returns its exit code and error.
func (p *PTY) Wait() (int, error) {
	<-p.exited
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.code, p.waitErr
}
