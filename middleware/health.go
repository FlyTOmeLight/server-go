package middleware

import (
	"context"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/FlyTOmeLight/server-go/logger"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

// HealthCheck reports whether a dependency is ready and honors context cancellation.
type HealthCheck func(ctx context.Context) error

// Healthz checks the owning host's readiness without process-wide configuration.
func Healthz(ready func() bool) core.HandlerFunc {
	return func(c *core.Context) {
		if ready != nil && ready() {
			c.String(http.StatusOK, "healthz")
			return
		}
		c.AbortWithStatus(http.StatusServiceUnavailable)
	}
}

func Liveness() core.HandlerFunc {
	return func(c *core.Context) {
		c.JSON(http.StatusOK, map[string]string{"status": "ok"})
	}
}

func Readiness(ready func() bool, checks map[string]HealthCheck) core.HandlerFunc {
	snapshot := maps.Clone(checks)
	return ReadinessWithChecks(ready, func() map[string]HealthCheck { return snapshot })
}

// ReadinessWithChecks shares an immutable snapshot and its results among concurrent probes.
func ReadinessWithChecks(ready func() bool, checks func() map[string]HealthCheck) core.HandlerFunc {
	type response struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	type probe struct {
		done    chan struct{}
		outcome readinessResult
	}
	var mu sync.Mutex
	var pending *probe
	// Each handler has one shared flight. Closing done publishes the result to
	// its waiters, and the next request can immediately start a fresh probe.
	joinProbe := func(ctx context.Context) *probe {
		mu.Lock()
		defer mu.Unlock()
		if pending != nil {
			return pending
		}
		current := &probe{done: make(chan struct{})}
		pending = current
		go func() {
			defer func() {
				mu.Lock()
				pending = nil
				close(current.done)
				mu.Unlock()
			}()
			current.outcome = runReadinessChecks(ctx, checks)
		}()
		return current
	}
	return func(c *core.Context) {
		unavailable := func(statuses map[string]string) {
			c.JSON(http.StatusServiceUnavailable, response{Status: "unavailable", Checks: statuses})
		}
		if ready == nil || !ready() {
			unavailable(map[string]string{})
			return
		}

		ctx := c.Request.Context()
		current := joinProbe(ctx)
		select {
		case <-current.done:
			outcome := current.outcome
			if !outcome.passed || ctx.Err() != nil || !ready() {
				unavailable(outcome.statuses)
				return
			}
			c.JSON(http.StatusOK, response{Status: "ok", Checks: outcome.statuses})
		case <-ctx.Done():
			unavailable(map[string]string{})
		}
	}
}

type readinessResult struct {
	statuses map[string]string
	passed   bool
}

func runReadinessChecks(parent context.Context, checks func() map[string]HealthCheck) (outcome readinessResult) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()
	defer func() {
		if event := recover(); event != nil {
			logger.Errorf(ctx, "readiness check snapshot panicked: %v", event)
			outcome = readinessResult{statuses: map[string]string{}}
		}
	}()
	var snapshot map[string]HealthCheck
	if checks != nil {
		snapshot = checks()
	}
	statuses := make(map[string]string, len(snapshot))
	type result struct{ name, status string }
	results := make(chan result, len(snapshot))
	for name, check := range snapshot {
		statuses[name] = "timeout"
		go func() {
			results <- result{name: name, status: healthCheckStatus(ctx, name, check)}
		}()
	}
	passed := true
	for range snapshot {
		select {
		case result := <-results:
			statuses[result.name] = result.status
			passed = passed && result.status == "ok"
		case <-ctx.Done():
			return readinessResult{statuses: statuses}
		}
	}
	return readinessResult{statuses: statuses, passed: passed && ctx.Err() == nil}
}

func healthCheckStatus(ctx context.Context, name string, check HealthCheck) (status string) {
	defer func() {
		if event := recover(); event != nil {
			logger.Errorf(ctx, "health check %q panicked: %v", name, event)
			status = "failed"
		}
	}()
	if ctx.Err() != nil {
		return "timeout"
	}
	if check == nil {
		return "failed"
	}
	err := check(ctx)
	if ctx.Err() != nil {
		return "timeout"
	}
	if err != nil {
		return "failed"
	}
	return "ok"
}
