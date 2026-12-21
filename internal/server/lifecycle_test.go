package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestLifecycleShutdownWaitsForWorkers(t *testing.T) {
	l := NewLifecycle(context.Background())
	var stopped atomic.Bool
	started := make(chan struct{})
	l.Go(func() {
		close(started)
		<-l.Context().Done()
		time.Sleep(50 * time.Millisecond) // finishing the item in hand
		stopped.Store(true)
	})
	<-started
	if !l.Shutdown(5 * time.Second) {
		t.Fatal("Shutdown timed out")
	}
	if !stopped.Load() {
		t.Fatal("Shutdown returned before the worker finished")
	}
}

func TestLifecycleShutdownTimesOut(t *testing.T) {
	l := NewLifecycle(context.Background())
	release := make(chan struct{})
	defer close(release)
	l.Go(func() { <-release })
	if l.Shutdown(20 * time.Millisecond) {
		t.Fatal("Shutdown reported done with a stuck worker")
	}
}

func TestLifecycleRefusesWorkersAfterShutdown(t *testing.T) {
	l := NewLifecycle(context.Background())
	l.Shutdown(time.Second)
	ran := false
	l.Go(func() { ran = true })
	l.Shutdown(time.Second)
	if ran {
		t.Fatal("a worker started after Shutdown")
	}
	if l.Context().Err() == nil {
		t.Fatal("context not cancelled")
	}
}

func TestLifecycleParentCancelStopsWorkers(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	l := NewLifecycle(parent)
	done := make(chan struct{})
	l.Go(func() { <-l.Context().Done(); close(done) })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker not stopped by the parent context")
	}
	l.Shutdown(time.Second)
}
