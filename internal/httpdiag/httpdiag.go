// Package httpdiag registers optional HTTP diagnostic integrations without forcing
// host or httpintegration to statically link every diagnostic backend.
package httpdiag

import (
	"sync"

	"github.com/FlyTOmeLight/server-go/conf"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

var (
	mu         sync.RWMutex
	adminSetup func(*core.Engine, conf.HTTPServerConfig) error
	metricsFn  func() core.HandlerFunc
	swaggerFn  func(prefix string) core.HandlerFunc
)

// RegisterAdminSetup registers the diagnostic route installer for admin listeners.
func RegisterAdminSetup(fn func(*core.Engine, conf.HTTPServerConfig) error) {
	mu.Lock()
	defer mu.Unlock()
	adminSetup = fn
}

// InstallAdmin installs registered diagnostic routes on an admin router.
func InstallAdmin(engine *core.Engine, cfg conf.HTTPServerConfig) error {
	mu.RLock()
	fn := adminSetup
	mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(engine, cfg)
}

// RegisterMetrics registers the Prometheus metrics handler factory.
func RegisterMetrics(fn func() core.HandlerFunc) {
	mu.Lock()
	defer mu.Unlock()
	metricsFn = fn
}

// Metrics returns the registered metrics handler factory, if any.
func Metrics() func() core.HandlerFunc {
	mu.RLock()
	defer mu.RUnlock()
	return metricsFn
}

// RegisterSwagger registers the Swagger handler factory.
func RegisterSwagger(fn func(prefix string) core.HandlerFunc) {
	mu.Lock()
	defer mu.Unlock()
	swaggerFn = fn
}

// Swagger returns the registered Swagger handler factory, if any.
func Swagger() func(prefix string) core.HandlerFunc {
	mu.RLock()
	defer mu.RUnlock()
	return swaggerFn
}
