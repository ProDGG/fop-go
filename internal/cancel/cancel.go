// Package cancel lets long computations stop when a context is done. The layout
// engines are deeply recursive and most of their functions return no error, so a
// check panics with Stopped and the entry points turn that into an error again.
package cancel

import (
	"context"
	"fmt"
	"io"
)

// Checker looks at a context every now and then. A nil Checker never stops
// anything. It belongs to a single rendering run and is not safe for concurrent
// use (the context may be cancelled from anywhere, of course).
type Checker struct {
	ctx context.Context
	n   uint
	err error
}

// New returns a checker for ctx; nil when ctx cannot be cancelled.
func New(ctx context.Context) *Checker {
	if ctx == nil || ctx.Done() == nil {
		return nil
	}
	return &Checker{ctx: ctx}
}

// Context returns the context, never nil.
func (c *Checker) Context() context.Context {
	if c == nil {
		return context.Background()
	}
	return c.ctx
}

// Stopped is the panic value of Check and Tick.
type Stopped struct{ Err error }

// Err returns why the work has to stop, nil when it goes on. The error matches
// context.Canceled or context.DeadlineExceeded, and the cause, if one was given.
func (c *Checker) Err() error {
	if c == nil {
		return nil
	}
	if c.err == nil {
		if err := c.ctx.Err(); err != nil {
			if cause := context.Cause(c.ctx); cause != nil && cause != err {
				c.err = fmt.Errorf("fop: rendering stopped: %w (%w)", err, cause)
			} else {
				c.err = fmt.Errorf("fop: rendering stopped: %w", err)
			}
		}
	}
	return c.err
}

// TickErr is Err for places that are passed very often: it looks at the context
// only every 64th time.
func (c *Checker) TickErr() error {
	if c == nil {
		return nil
	}
	if c.n++; c.n%64 != 0 {
		return c.err
	}
	return c.Err()
}

// Check panics with Stopped when the work has to stop.
func (c *Checker) Check() {
	if c != nil {
		if err := c.Err(); err != nil {
			panic(Stopped{err})
		}
	}
}

// Tick is Check for places that are passed very often.
func (c *Checker) Tick() {
	if c != nil {
		if err := c.TickErr(); err != nil {
			panic(Stopped{err})
		}
	}
}

// Reader passes r on and checks before every read, for decoders of the standard
// library.
func (c *Checker) Reader(r io.Reader) io.Reader {
	if c == nil {
		return r
	}
	return checkedReader{r, c}
}

type checkedReader struct {
	r io.Reader
	c *Checker
}

func (r checkedReader) Read(p []byte) (int, error) {
	r.c.Check()
	return r.r.Read(p)
}
