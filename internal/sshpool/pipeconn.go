package sshpool

import (
	"io"
	"net"
	"sync"
	"time"
)

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

// PipeConn wraps a subprocess stdout (ReadCloser) and stdin (WriteCloser) as a net.Conn
// so golang.org/x/crypto/ssh can multiplex channels over `colab ssh --proxy-mode`.
type PipeConn struct {
	r         io.ReadCloser
	w         io.WriteCloser
	closeOnce sync.Once
	onClose   func()
}

// NewPipeConn wraps reader, writer, and an optional cleanup hook.
func NewPipeConn(r io.ReadCloser, w io.WriteCloser, onClose func()) *PipeConn {
	return &PipeConn{
		r:       r,
		w:       w,
		onClose: onClose,
	}
}

func (c *PipeConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *PipeConn) Write(p []byte) (int, error) { return c.w.Write(p) }

func (c *PipeConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err1 := c.w.Close()
		err2 := c.r.Close()
		if c.onClose != nil {
			c.onClose()
		}
		if err1 != nil {
			err = err1
		} else {
			err = err2
		}
	})
	return err
}

func (c *PipeConn) LocalAddr() net.Addr  { return pipeAddr("colab-web") }
func (c *PipeConn) RemoteAddr() net.Addr { return pipeAddr("colab-runtime") }

func (c *PipeConn) SetDeadline(t time.Time) error      { return nil }
func (c *PipeConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *PipeConn) SetWriteDeadline(t time.Time) error { return nil }
