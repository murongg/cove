//go:build !((darwin && !ios) || (linux && !android) || windows)

package pty

type sys struct{}

func (p *PTY) start(Options) error             { return ErrUnsupported }
func (p *PTY) wait() (int, error)              { return 0, ErrUnsupported }
func (p *PTY) Read([]byte) (int, error)        { return 0, ErrUnsupported }
func (p *PTY) Write([]byte) (int, error)       { return 0, ErrUnsupported }
func (p *PTY) Resize(int, int, int, int) error { return ErrUnsupported }
func (p *PTY) Close() error                    { return nil }
func (p *PTY) Kill() error                     { return nil }
