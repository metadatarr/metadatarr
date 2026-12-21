package server

import (
	"context"
	"sync"
	"time"
)

// Lifecycle owns the server's background workers (the AI job loop, plan
// runner, subtitle batch, bulk and AI check jobs, whole-file reads...): they
// all run under one context and are waited for on shutdown. Jobs that
// persist their state keep it in the database, so a worker stopped here
// leaves them resumable: they continue at the next start.
type Lifecycle struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// NewLifecycle returns a Lifecycle whose context ends with parent or Shutdown.
func NewLifecycle(parent context.Context) *Lifecycle {
	ctx, cancel := context.WithCancel(parent)
	return &Lifecycle{ctx: ctx, cancel: cancel}
}

// Context is the context the background workers run under.
func (l *Lifecycle) Context() context.Context { return l.ctx }

// Go runs f in a tracked goroutine; once Shutdown has begun it does nothing.
func (l *Lifecycle) Go(f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		f()
	}()
}

// Shutdown stops accepting workers, cancels their context and waits up to
// timeout for them to return. It reports whether they all did.
func (l *Lifecycle) Shutdown(timeout time.Duration) bool {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	l.cancel()
	done := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(done)
	}()
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}
