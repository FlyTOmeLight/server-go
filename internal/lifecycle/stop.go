// Package lifecycle coordinates task completion before dependencies are released.
package lifecycle

import (
	"context"
	"errors"
	"sync"
	"time"
)

const DefaultCloseTimeout = 5 * time.Second

// Stopper shares successful completion between owners that may retry cleanup.
// A failed attempt retains ownership and permits a later retry.
type Stopper struct {
	mu      sync.Mutex
	stop    func(context.Context) error
	stopped bool
}

func NewStopper(stop func(context.Context) error) *Stopper {
	return &Stopper{stop: stop}
}

func (s *Stopper) Stop(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil
	}
	if err := s.stop(ctx); err != nil {
		return err
	}
	s.stopped = true
	return nil
}

// Stop gives the first attempt its own timeout within the caller's shutdown
// budget. A deadline failure can be retried within the remaining budget.
// stopped reports whether the task confirmed that dependencies can be released.
func Stop(ctx context.Context, timeout time.Duration, stop func(context.Context) error) (err error, stopped bool) {
	attempt := func() error {
		cleanupCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return stop(cleanupCtx)
	}
	err = attempt()
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		retryErr := attempt()
		return errors.Join(err, retryErr), retryErr == nil
	}
	return err, err == nil
}
