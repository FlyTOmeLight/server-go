// Package app assembles configuration, resources and an HTTP host into one lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	server "github.com/FlyTOmeLight/server-go"
	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/host"
	"github.com/FlyTOmeLight/server-go/internal/lifecycle"
	"github.com/FlyTOmeLight/server-go/logger"
	"github.com/FlyTOmeLight/server-go/middleware"
)

type Options struct {
	ConfigPath   string
	LogConfig    *logger.Config
	Setup        host.Setup
	InitTimeout  time.Duration // Assembly and service startup share this budget. Zero uses 15 seconds.
	CloseTimeout time.Duration // Bounds HTTP draining and individual cleanup attempts. Zero uses 5 seconds.
}

// Runtime is available during assembly. Run owns Config, Log, initialized modules
// and added services. Register modules, services and health checks synchronously during build.
// Assembly must not start tasks using its initialization context.
type Runtime struct {
	Config       *conf.Manager
	Log          *logger.Logger
	services     []host.Service
	healthChecks []healthCheckEntry
	cleanup      []cleanupOperation
	frozen       atomic.Bool
}

var errRuntimeFrozen = errors.New("application build has finished: runtime is frozen")

type cleanupOperation struct {
	release func(context.Context) error
	service bool
}

type healthCheckEntry struct {
	name  string
	check middleware.HealthCheck
}

// Initialize transfers module ownership to Run, including failed rollback cleanup.
// Modules are initialized in order and closed in reverse order.
func (r *Runtime) Initialize(ctx context.Context, modules ...server.Module) error {
	if r.frozen.Load() {
		return errRuntimeFrozen
	}
	b := server.NewBootstrap(modules...)
	r.cleanup = append(r.cleanup, cleanupOperation{release: b.Close})
	return b.Initialize(ctx)
}

// AddService transfers a constructed service to Run. Stop is also called when
// assembly, route registration or startup fails. Failed stops can be retried;
// dependencies remain open until stopping succeeds.
func (r *Runtime) AddService(service host.Service) error {
	if r.frozen.Load() {
		return errRuntimeFrozen
	}
	if service == nil {
		return errors.New("service is nil")
	}
	owned := &ownedService{Service: service, stopper: lifecycle.NewStopper(service.Stop)}
	r.services = append(r.services, owned)
	r.cleanup = append(r.cleanup, cleanupOperation{release: owned.Stop, service: true})
	return nil
}

// RegisterHealthCheck adds a dependency check to /readyz during build.
// Registering the same name again replaces the previous check.
func (r *Runtime) RegisterHealthCheck(name string, check middleware.HealthCheck) error {
	if r.frozen.Load() {
		return errRuntimeFrozen
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("health check name is blank")
	}
	if check == nil {
		return fmt.Errorf("health check %q is nil", name)
	}
	r.healthChecks = append(r.healthChecks, healthCheckEntry{name: name, check: check})
	return nil
}

type ownedService struct {
	host.Service
	stopper *lifecycle.Stopper
}

func (s *ownedService) Stop(ctx context.Context) error {
	return s.stopper.Stop(ctx)
}

// Run constructs configuration and logging, invokes build under an initialization
// deadline with a typed configuration decoded once from the startup snapshot,
// watches configuration and runs one HTTP host. Cancellation stops the
// host before services and modules are released. The caller owns process signals.
// Build must release partial resources that it has not transferred to Runtime.
func Run[T any](ctx context.Context, options Options, build func(context.Context, *Runtime, *T) error) (result error) {
	if build == nil {
		return errors.New("application build function is nil")
	}
	if options.InitTimeout < 0 {
		return errors.New("InitTimeout must be non-negative")
	}
	if options.CloseTimeout < 0 {
		return errors.New("CloseTimeout must be non-negative")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.InitTimeout == 0 {
		options.InitTimeout = 15 * time.Second
	}
	if options.CloseTimeout == 0 {
		options.CloseTimeout = lifecycle.DefaultCloseTimeout
	}
	if options.LogConfig == nil {
		options.LogConfig = &logger.Config{Level: "info", Outputs: []logger.Output{{Type: "console"}}}
	}
	log, err := logger.NewLogger(options.LogConfig)
	if err != nil {
		return err
	}
	r := &Runtime{Log: log}
	runCtx, cancelRun := context.WithCancel(logger.WithContext(ctx, log))
	stopWatching := func() error {
		cancelRun()
		if r.Config != nil {
			return r.Config.Close(context.WithoutCancel(runCtx))
		}
		return nil
	}
	defer func() {
		result = errors.Join(result, stopWatching())
		cleanupCtx := context.WithoutCancel(ctx)
		// Only time spent stopping services consumes their shared budget.
		stopBudget := options.CloseTimeout
		for _, v := range slices.Backward(r.cleanup) {
			if v.service {
				stopCtx, cancel := context.WithTimeout(cleanupCtx, stopBudget)
				deadline, _ := stopCtx.Deadline()
				err, stopped := lifecycle.Stop(stopCtx, options.CloseTimeout, v.release)
				stopBudget = time.Until(deadline)
				cancel()
				result = errors.Join(result, err)
				if !stopped {
					_ = log.Sync()
					return
				}
				continue
			}
			closeCtx, cancel := context.WithTimeout(cleanupCtx, options.CloseTimeout)
			result = errors.Join(result, v.release(closeCtx))
			cancel()
		}
		log.Close()
	}()
	r.Config, err = conf.NewManager(options.ConfigPath)
	if err != nil {
		return err
	}
	var config T
	if err := r.Config.Snapshot().Unmarshal(&config); err != nil {
		return fmt.Errorf("decode application config: %w", err)
	}
	initCtx, cancelInit := context.WithTimeout(runCtx, options.InitTimeout)
	startupDeadline, _ := initCtx.Deadline()
	err = build(initCtx, r, &config)
	r.frozen.Store(true)
	if err == nil {
		err = initCtx.Err()
	}
	cancelInit()
	if err != nil {
		return err
	}
	if err := runCtx.Err(); err != nil {
		return err
	}
	h, err := host.NewHTTPHostWithOptions(
		r.Config, log, options.Setup, host.HTTPHostOptions{CloseTimeout: options.CloseTimeout}, r.services...,
	)
	if err != nil {
		return err
	}
	r.cleanup = append(r.cleanup, cleanupOperation{release: func(context.Context) error { return h.Close() }})
	for _, entry := range r.healthChecks {
		h.RegisterHealthCheck(entry.name, entry.check)
	}
	if err := r.Config.Watch(
		runCtx,
		func(err error) { logger.Errorf(runCtx, "reload configuration: %v", err) },
	); err != nil {
		return err
	}
	startupTimeout := time.Until(startupDeadline)
	if startupTimeout <= 0 {
		return context.DeadlineExceeded
	}
	return h.RunWithShutdownHook(runCtx, startupTimeout, stopWatching)
}
