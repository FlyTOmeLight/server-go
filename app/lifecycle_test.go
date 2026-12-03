package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlyTOmeLight/server-go/conf"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

type lifecycleService struct {
	start func(context.Context) error
	stop  func(context.Context) error
}

func (s *lifecycleService) RegisterRoutes(*core.RouterGroup) error { return nil }

func (s *lifecycleService) Start(ctx context.Context) error { return s.start(ctx) }

func (s *lifecycleService) Stop(ctx context.Context) error { return s.stop(ctx) }

type lifecycleModule struct{ closed atomic.Bool }

func (m *lifecycleModule) Initialize(context.Context) error { return nil }

func (m *lifecycleModule) Close(context.Context) error { m.closed.Store(true); return nil }

type slowCloseModule struct {
	lifecycleModule
	delay time.Duration
}

func (m *slowCloseModule) Close(ctx context.Context) error {
	timer := time.NewTimer(m.delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return m.lifecycleModule.Close(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRunRollbackExcludesModuleCloseFromServiceStopBudget(t *testing.T) {
	options := testOptions(t)
	const timeout = 250 * time.Millisecond
	options.CloseTimeout = timeout
	dependency := &lifecycleModule{}
	first := &slowCloseModule{delay: 3 * timeout / 5}
	second := &slowCloseModule{delay: 3 * timeout / 5}
	var budget time.Duration
	service := &lifecycleService{
		stop: func(ctx context.Context) error {
			if !first.closed.Load() || !second.closed.Load() || dependency.closed.Load() {
				t.Error("service stopped out of rollback order")
			}
			deadline, _ := ctx.Deadline()
			budget = time.Until(deadline)
			return ctx.Err()
		},
	}
	buildFailure := errors.New("build failed after initialization")
	err := Run(t.Context(), options, func(ctx context.Context, runtime *Runtime, _ *struct{}) error {
		if err := runtime.Initialize(ctx, dependency); err != nil {
			return err
		}
		if err := runtime.AddService(service); err != nil {
			return err
		}
		if err := runtime.Initialize(ctx, first); err != nil {
			return err
		}
		if err := runtime.Initialize(ctx, second); err != nil {
			return err
		}
		return buildFailure
	})
	if !errors.Is(err, buildFailure) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("rollback returned %v, want only the build error", err)
	}
	if budget < 4*timeout/5 || budget > timeout || !dependency.closed.Load() {
		t.Fatalf("service stop budget = %v, dependency closed = %v", budget, dependency.closed.Load())
	}
}

func testListeningOptions(t *testing.T, httpConfig string) (Options, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	options := testOptions(t)
	config, err := os.ReadFile(options.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	configured := strings.Replace(string(config), "127.0.0.1:0", address, 1) + httpConfig
	if err := os.WriteFile(options.ConfigPath, []byte(configured), 0o600); err != nil {
		t.Fatal(err)
	}
	return options, address
}

func TestRunReadinessChecks(t *testing.T) {
	options, address := testListeningOptions(t, "PreStopDelay = 500\n")
	testCtx, stopTest := context.WithTimeout(t.Context(), 5*time.Second)
	defer stopTest()
	ctx, cancel := context.WithCancel(testCtx)
	done := make(chan error, 1)
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Run did not stop")
		}
	})

	unavailable := errors.New("db unavailable")
	var dbFailed atomic.Bool
	go func() {
		done <- Run(ctx, options, func(_ context.Context, runtime *Runtime, _ *struct{}) error {
			if err := runtime.RegisterHealthCheck("db", func(context.Context) error { return unavailable }); err != nil {
				return err
			}
			return runtime.RegisterHealthCheck("db", func(context.Context) error {
				if dbFailed.Load() {
					return unavailable
				}
				return nil
			})
		})
	}()

	client := &http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()
	waitReady := func(wantCode int, wantBody string) {
		t.Helper()
		request, err := http.NewRequestWithContext(testCtx, http.MethodGet, "http://"+address+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			response, requestErr := client.Do(request)
			var code int
			var body []byte
			if requestErr == nil {
				code = response.StatusCode
				body, err = io.ReadAll(response.Body)
				_ = response.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				if code == wantCode {
					if string(body) != wantBody {
						t.Fatalf("/readyz body = %s, want %s", body, wantBody)
					}
					return
				}
			}
			select {
			case <-testCtx.Done():
				t.Fatalf(
					"/readyz returned %d %s (%v), want %d %s",
					code,
					body,
					requestErr,
					wantCode,
					wantBody,
				)
			case <-ticker.C:
			}
		}
	}

	const ready = `{"status":"ok","checks":{"db":"ok"}}`
	waitReady(http.StatusOK, ready)
	dbFailed.Store(true)
	waitReady(http.StatusServiceUnavailable, `{"status":"unavailable","checks":{"db":"failed"}}`)
	dbFailed.Store(false)
	waitReady(http.StatusOK, ready)
	cancel()
	waitReady(http.StatusServiceUnavailable, `{"status":"unavailable","checks":{}}`)
}

func TestRunCloseTimeoutBoundsHTTPDrainAndServiceStop(t *testing.T) {
	options, address := testListeningOptions(t, "")
	const timeout = 250 * time.Millisecond
	options.CloseTimeout = timeout
	entered := make(chan struct{})
	drained := make(chan time.Time, 1)
	options.Setup = func(engine *core.Engine, _ *conf.Config) error {
		engine.GET("/in-flight", func(c *core.Context) {
			close(entered)
			<-c.Request.Context().Done()
			drained <- time.Now()
		})
		return nil
	}
	stopBudget := make(chan time.Duration, 1)
	var stops int
	service := &lifecycleService{
		start: func(context.Context) error { return nil },
		stop: func(ctx context.Context) error {
			stops++
			if stops > 1 {
				return nil
			}
			deadline, _ := ctx.Deadline()
			stopBudget <- time.Until(deadline)
			<-ctx.Done()
			return ctx.Err()
		},
	}
	testCtx, stopTest := context.WithTimeout(context.Background(), 3*time.Second)
	defer stopTest()
	ctx, cancel := context.WithCancel(testCtx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, options, func(_ context.Context, runtime *Runtime, _ *struct{}) error {
			return runtime.AddService(service)
		})
	}()
	var conn net.Conn
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for conn == nil {
		var err error
		conn, err = (&net.Dialer{}).DialContext(testCtx, "tcp", address)
		if err == nil {
			break
		}
		select {
		case runErr := <-done:
			t.Fatalf("Run exited before serving: %v", runErr)
		case <-testCtx.Done():
			t.Fatalf("connect to HTTP host: %v", err)
		case <-ticker.C:
		}
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET /in-flight HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-testCtx.Done():
		t.Fatal("request did not enter")
	}
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run returned %v, want shutdown deadline", err)
		}
		if elapsed := time.Since(start); elapsed > 3*timeout {
			t.Fatalf("shutdown elapsed = %v, want at most %v", elapsed, 3*timeout)
		}
	case <-testCtx.Done():
		t.Fatal("shutdown exceeded the configured budgets")
	}
	select {
	case end := <-drained:
		if elapsed := end.Sub(start); elapsed < timeout || elapsed > 2*timeout {
			t.Fatalf("HTTP drain elapsed = %v, want about %v", elapsed, timeout)
		}
	default:
		t.Fatal("shutdown did not cancel the in-flight request")
	}
	select {
	case budget := <-stopBudget:
		if budget < timeout-50*time.Millisecond || budget > timeout {
			t.Fatalf("service stop budget = %v, want about %v", budget, timeout)
		}
	default:
		t.Fatal("shutdown did not stop the service")
	}
}

func TestRunJoinsWorkerAfterStopDeadlineBeforeClosingDependency(t *testing.T) {
	options := testOptions(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	module := &lifecycleModule{}
	workerDone, release, retry := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var stops atomic.Int32
	service := &lifecycleService{
		start: func(ctx context.Context) error {
			go func() {
				<-ctx.Done()
				<-release
				close(workerDone)
			}()
			cancel()
			return nil
		},
		stop: func(ctx context.Context) error {
			if stops.Add(1) == 1 {
				return context.DeadlineExceeded
			}
			close(retry)
			select {
			case <-workerDone:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, options, func(ctx context.Context, runtime *Runtime, _ *struct{}) error {
			if err := runtime.Initialize(ctx, module); err != nil {
				return err
			}
			return runtime.AddService(service)
		})
	}()
	select {
	case <-retry:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("stop did not retry waiting for the worker")
	}
	premature := module.closed.Load()
	select {
	case err := <-done:
		close(release)
		t.Fatalf("Run returned before worker completion: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("lost stop deadline: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not join the worker")
	}
	if premature || !module.closed.Load() || stops.Load() != 2 {
		t.Fatalf(
			"dependency release: premature=%v closed=%v stops=%d",
			premature,
			module.closed.Load(),
			stops.Load(),
		)
	}
}

func TestRunPreservesDependenciesWhenServiceStopFails(t *testing.T) {
	module := &lifecycleModule{}
	failure := errors.New("worker has not stopped")
	service := &lifecycleService{
		start: func(context.Context) error { return nil },
		stop:  func(context.Context) error { return failure },
	}
	err := Run(
		context.Background(),
		testOptions(t),
		func(ctx context.Context, runtime *Runtime, _ *struct{}) error {
			if err := runtime.Initialize(ctx, module); err != nil {
				return err
			}
			if err := runtime.AddService(service); err != nil {
				return err
			}
			return errors.New("assembly failed")
		},
	)
	if !errors.Is(err, failure) || module.closed.Load() {
		t.Fatalf("failed stop released dependency: err=%v closed=%v", err, module.closed.Load())
	}
}

func TestRunJoinsConfigWatcherBeforeFailedServiceStop(t *testing.T) {
	options := testOptions(t)
	data, err := os.ReadFile(options.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	next := append(data, "\n[Business]\nEnabled=true\n"...)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entered, committed, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseReload := sync.OnceFunc(func() { close(release) })
	defer releaseReload()
	stopped := make(chan struct{}, 2)
	failure := errors.New("worker has not stopped")
	service := &lifecycleService{
		start: func(ctx context.Context) error {
			if err := os.WriteFile(options.ConfigPath, next, 0o600); err != nil {
				return err
			}
			select {
			case <-entered:
				cancel()
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		stop: func(context.Context) error {
			stopped <- struct{}{}
			return failure
		},
	}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, options, func(_ context.Context, runtime *Runtime, _ *struct{}) error {
			runtime.Config.Subscribe(func(_, _ *conf.Config, _ []string) (func(), error) {
				close(entered)
				<-release
				return func() { close(committed) }, nil
			})
			return runtime.AddService(service)
		})
	}()
	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatal("configuration reload did not trigger shutdown")
		}
	case err := <-done:
		t.Fatalf("Run exited before configuration reload started: %v", err)
	}
	select {
	case <-stopped:
		t.Fatal("service stopped while a configuration reload was in progress")
	case <-time.After(100 * time.Millisecond):
	}
	releaseReload()
	select {
	case err := <-done:
		if !errors.Is(err, failure) {
			t.Fatalf("service stop error was lost: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not finish after the configuration reload completed")
	}
	select {
	case <-committed:
	default:
		t.Fatal("Run did not wait for the configuration watcher")
	}
}

func TestInitializationBudgetIncludesServiceStartup(t *testing.T) {
	options := testOptions(t)
	options.InitTimeout = 20 * time.Millisecond
	module := &lifecycleModule{}
	rescue := make(chan struct{})
	service := &lifecycleService{
		start: func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-rescue:
				return errors.New("test released blocked startup")
			}
		},
		stop: func(context.Context) error { return nil },
	}
	done := make(chan error, 1)
	go func() {
		done <- Run(context.Background(), options, func(ctx context.Context, runtime *Runtime, _ *struct{}) error {
			if err := runtime.Initialize(ctx, module); err != nil {
				return err
			}
			return runtime.AddService(service)
		})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || !module.closed.Load() {
			t.Fatalf("startup deadline did not clean up: err=%v closed=%v", err, module.closed.Load())
		}
	case <-time.After(3 * time.Second):
		close(rescue)
		<-done
		t.Fatal("initialization budget did not cancel Start")
	}
}
