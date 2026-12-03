// Package httpintegration explicitly installs optional server-go HTTP features.
package httpintegration

import (
	"errors"
	"fmt"

	"github.com/FlyTOmeLight/server-go/auth"
	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/console"
	"github.com/FlyTOmeLight/server-go/internal/httpdiag"
	"github.com/FlyTOmeLight/server-go/middleware"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

func init() {
	httpdiag.RegisterAdminSetup(installDiagnostics)
}

// Install configures one engine before its business routes are registered.
// The host must install its error handling and recovery before calling Install.
// Dapr subscriptions and route-level idempotence are assembled separately.
func Install(engine *core.Engine, config *conf.Config) error {
	return InstallWithAuth(engine, config, nil)
}

// InstallWithAuth installs an explicit authentication handler before protected
// assets and business routes. AuthCenter requires a handler such as
// auth.TrustedIdentityHeaders with a gateway verifier; no headers are trusted by default.
func InstallWithAuth(engine *core.Engine, config *conf.Config, authenticate core.HandlerFunc) error {
	if engine == nil || config == nil {
		return errors.New("HTTP integrations require an engine and config")
	}
	if config.RunMode == conf.RunModeRelease && config.HTTPServer.PprofEnable &&
		config.HTTPServer.AdminListen == "" {
		return errors.New("HTTPServer.PprofEnable requires HTTPServer.AdminListen in release mode")
	}
	switch config.HTTPServer.AuthType {
	case "", conf.AuthTypeFake:
		if authenticate == nil && config.RunMode == conf.RunModeRelease {
			return errors.New("fake or implicit authentication is not allowed in release mode")
		}
	case conf.AuthTypeAuthCenter:
		if authenticate == nil {
			return errors.New("AuthCenter requires an explicit verified authentication handler")
		}
	default:
		return fmt.Errorf("unsupported HTTP authentication mode: %q", config.HTTPServer.AuthType)
	}

	switch config.RunMode {
	case conf.RunModeDebug, conf.RunModeTest:
		engine.Use(
			middleware.Debug(config.HTTPServer.Trace.PrefixFilters, config.HTTPServer.Trace.SuffixFilters),
		)
	}
	if config.HTTPServer.AdminListen == "" {
		if err := installDiagnostics(engine, config.HTTPServer); err != nil {
			return err
		}
	}
	engine.GET("/feature", middleware.Feature(config.Feature))
	middleware.Asset(config.HTTPServer.Assets, false, engine)
	if config.HTTPServer.ConsoleEnable {
		console.RegisterConsoleAPI(engine, config)
	}
	if authenticate != nil {
		engine.Use(authenticate)
	} else if err := auth.Use(engine, config); err != nil {
		return err
	}
	middleware.Asset(config.HTTPServer.Assets, true, engine)
	return nil
}

// InstallDiagnostics installs the enabled profiling, metrics, and Swagger routes
// whose providers have been imported.
func InstallDiagnostics(engine *core.Engine, config conf.HTTPServerConfig) {
	_ = registerDiagnostics(engine, config, false)
}

func installDiagnostics(engine *core.Engine, config conf.HTTPServerConfig) error {
	return registerDiagnostics(engine, config, true)
}

func registerDiagnostics(engine *core.Engine, config conf.HTTPServerConfig, requireProviders bool) error {
	metrics, swagger := httpdiag.Metrics(), httpdiag.Swagger()
	if requireProviders && config.MetricsEnable && metrics == nil {
		return errors.New("metrics enabled but github.com/FlyTOmeLight/server-go/metrics is not imported")
	}
	if requireProviders && config.SwaggerEnable && swagger == nil {
		return errors.New("swagger enabled but github.com/FlyTOmeLight/server-go/swagger is not imported")
	}
	if config.PprofEnable {
		registerPprof(engine, "/pprof")
	}
	if config.MetricsEnable && metrics != nil {
		engine.GET("/metrics", metrics())
	}
	if config.SwaggerEnable && swagger != nil {
		engine.GET("/swagger/*any", swagger(config.SwaggerDocPrefix))
	}
	return nil
}
