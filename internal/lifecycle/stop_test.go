package lifecycle

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestStopRetryHonorsShutdownDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout = time.Second
		const budget = timeout + 100*time.Millisecond
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()

		start := time.Now()
		var attempts []time.Duration
		err, stopped := Stop(ctx, timeout, func(ctx context.Context) error {
			attempts = append(attempts, time.Since(start))
			<-ctx.Done()
			return ctx.Err()
		})
		if stopped || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Stop = %v, %v; want deadline failure", err, stopped)
		}
		if len(attempts) != 2 || attempts[1] != timeout || time.Since(start) != budget {
			t.Fatalf(
				"stop attempts at %v, elapsed %v; want a retry within %v",
				attempts,
				time.Since(start),
				budget,
			)
		}
	})
}
