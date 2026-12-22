package agent

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/JackZhao98/tofibot/internal/provider"
)

// A wake is a hint, never the input itself. The model loop is the sole
// reader of the durable inbox. A watcher only spans one call.
type modelSteering struct {
	wake    <-chan struct{}
	pending func() bool
}

// A wake can supersede an obsolete response or a transient failure. Keep
// permanent failures, account errors and long rate limits visible.
func steerableResponse(err error) bool {
	if err == nil {
		return true
	}
	return provider.RetryAfterOf(err) <= time.Minute && !providerAccountError(err) &&
		(errors.Is(err, context.Canceled) || provider.IsRetryable(err))
}

func (s modelSteering) ready() bool {
	select {
	case _, ok := <-s.wake:
		return ok && (s.pending == nil || s.pending())
	default:
		return false
	}
}

// Join the watcher before advancing to a tool, another call, or another
// inbox read. A signal racing a normal response also wins before dispatch.
func (s modelSteering) watch(ctx context.Context, cancel context.CancelFunc) func() bool {
	if s.wake == nil {
		return func() bool { return false }
	}
	done := make(chan bool, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				done <- false
				return
			case _, ok := <-s.wake:
				if !ok {
					done <- false
					return
				}
				if s.pending == nil || s.pending() {
					cancel()
					done <- true
					return
				}
			}
		}
	}()
	return func() bool { return <-done || s.ready() }
}

type toolWaitKey struct{}

// ToolWaitSignal lets an executor opt in while waiting for a resource before
// dispatch. A closed channel means to leave the queue. It never cancels the
// tool context. Outside a steerable call this returns a nil channel.
func ToolWaitSignal(ctx context.Context) <-chan struct{} {
	if signal, ok := ctx.Value(toolWaitKey{}).(func() <-chan struct{}); ok {
		return signal()
	}
	return nil
}

// The model watcher has already joined. Start a single watcher lazily, only
// for tools that opt in, and join it before the loop reads the next hint.
// Even a timed-out executor that outlives its call cannot start one later.
func (s modelSteering) toolContext(ctx context.Context) (context.Context, func() bool) {
	if s.wake == nil {
		return ctx, func() bool { return false }
	}
	var once sync.Once
	var signal chan struct{}
	var finish func() bool
	wait := func() <-chan struct{} {
		once.Do(func() {
			signal = make(chan struct{})
			watchCtx, cancel := context.WithCancel(ctx)
			join := s.watch(watchCtx, func() { close(signal) })
			finish = func() bool {
				cancel()
				return join()
			}
		})
		return signal
	}
	return context.WithValue(ctx, toolWaitKey{}, wait), func() bool {
		once.Do(func() {})
		return finish != nil && finish()
	}
}

// A user can interrupt a local backoff. Preserve a server-specified
// Retry-After across request replacement, including RetryProvider's own
// internal retries, and forward notifications to the existing observer.
type steerRetryFloor struct {
	until   time.Time
	attempt int
	err     error
}

func (f *steerRetryFloor) record(attempt int, err error) {
	if after := provider.RetryAfterOf(err); after > 0 && after <= time.Minute {
		*f = steerRetryFloor{time.Now().Add(after), attempt, err}
	}
}

func (f *steerRetryFloor) observe(ctx context.Context) context.Context {
	return provider.WithRetryObserver(ctx, func(attempt int, err error, delay time.Duration) {
		f.record(attempt, err)
		provider.ObserveRetry(ctx, attempt, err, delay)
	})
}

func (s modelSteering) wait(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		case _, ok := <-s.wake:
			if !ok {
				s.wake = nil
			} else if s.pending == nil || s.pending() {
				return
			}
		}
	}
}
