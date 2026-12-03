package httpintegration

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/auth"
	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/constants"
	"github.com/FlyTOmeLight/server-go/internal/httpdiag"
	_ "github.com/FlyTOmeLight/server-go/metrics"
	core "github.com/FlyTOmeLight/server-go/pkg"
	"github.com/FlyTOmeLight/server-go/swagger"
)

func TestInstallLeavesDisabledFeaturesAndDaprUnregistered(t *testing.T) {
	engine := gin.New()
	mode := gin.Mode()
	if err := Install(engine, &conf.Config{RunMode: conf.RunModeTest}); err != nil {
		t.Fatal(err)
	}
	if gin.Mode() != mode {
		t.Fatal("Install changed process-wide Gin mode")
	}
	routes := engine.Routes()
	if len(routes) != 1 || routes[0].Path != "/feature" {
		t.Fatalf("disabled optional features registered routes: %v", routes)
	}
}

func TestInstallEnablesConfiguredRoutesAndProtectsAssets(t *testing.T) {
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "file.txt"), []byte("asset"), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	identities := make(map[string]string)
	engine.Use(func(c *core.Context) {
		c.Next()
		identities[c.Request.URL.Path] = c.GetString(constants.KeyUserID)
	})
	config := &conf.Config{
		AppName: "example", AppCode: 1, RunMode: conf.RunModeTest,
		HTTPServer: conf.HTTPServerConfig{
			PprofEnable: true, MetricsEnable: true, SwaggerEnable: true, ConsoleEnable: true,
			ConsoleProxyNames: []string{"other"}, AuthType: conf.AuthTypeFake,
			Assets: []conf.HTTPServerAssetConfig{
				{URLPath: "/public", FilePath: assets},
				{URLPath: "/protected", FilePath: assets, AuthEnable: true},
			},
		},
		FakeAuth: conf.FakeAuthConfig{UserID: "configured-user"},
	}
	if err := Install(engine, config); err != nil {
		t.Fatal(err)
	}
	engine.GET("/business", func(c *core.Context) { c.String(http.StatusOK, c.GetString(constants.KeyUserID)) })
	paths := map[string]bool{}
	for _, route := range engine.Routes() {
		key := route.Method + " " + route.Path
		if paths[key] {
			t.Fatalf("duplicate route: %s", key)
		}
		paths[key] = true
	}
	for _, route := range []string{"GET /metrics", "GET /pprof/", "GET /swagger/*any", "GET /feature", "GET /example/api/*any", "POST /example/api/*any", "GET /other/api/*any"} {
		if !paths[route] {
			t.Errorf("missing configured route: %s", route)
		}
	}
	for _, test := range []struct {
		path string
		user string
	}{
		{path: "/public/file.txt"},
		{path: "/protected/file.txt", user: "configured-user"},
		{path: "/business", user: "configured-user"},
	} {
		writer := httptest.NewRecorder()
		engine.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, test.path, nil))
		if writer.Code != http.StatusOK || identities[test.path] != test.user {
			t.Errorf("route %s: status %d identity %q", test.path, writer.Code, identities[test.path])
		}
	}
}

func TestInstallWithAdminListenerKeepsDiagnosticsOffBusinessRouter(t *testing.T) {
	engine := gin.New()
	config := &conf.Config{
		RunMode: conf.RunModeTest,
		HTTPServer: conf.HTTPServerConfig{
			AdminListen: "127.0.0.1:9090", PprofEnable: true, MetricsEnable: true, SwaggerEnable: true,
		},
	}
	if err := InstallWithAuth(engine, config, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/pprof/", "/metrics", "/swagger/index.html", "/feature"} {
		writer := httptest.NewRecorder()
		engine.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, path, nil))
		want := http.StatusNotFound
		if path == "/feature" {
			want = http.StatusOK
		}
		if writer.Code != want {
			t.Errorf("GET %s = %d, want %d", path, writer.Code, want)
		}
	}
}

func TestInstallDiagnosticsUsesEngineSwaggerPrefix(t *testing.T) {
	original := swagger.DocPrefix
	t.Cleanup(func() { swagger.DocPrefix = original })
	swagger.DocPrefix = "diagnostics-default"
	for _, prefix := range []string{"diagnostics-first", "diagnostics-second", swagger.DocPrefix} {
		swagger.Register(prefix, []byte(`{"title":"`+prefix+`"}`))
	}
	for _, test := range []struct {
		prefix, want string
	}{
		{prefix: "diagnostics-first", want: "diagnostics-first"},
		{prefix: "diagnostics-second", want: "diagnostics-second"},
		{want: "diagnostics-default"},
	} {
		engine := gin.New()
		InstallDiagnostics(engine, conf.HTTPServerConfig{SwaggerEnable: true, SwaggerDocPrefix: test.prefix})
		writer := httptest.NewRecorder()
		engine.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
		if want := `{"title":"` + test.want + `"}`; writer.Code != http.StatusOK ||
			writer.Body.String() != want {
			t.Errorf(
				"prefix %q: swagger doc = HTTP %d %s, want %s",
				test.prefix,
				writer.Code,
				writer.Body,
				want,
			)
		}
	}
}

func TestInstallRejectsInvalidInputs(t *testing.T) {
	for _, test := range []struct {
		engine *core.Engine
		config *conf.Config
	}{
		{config: &conf.Config{}},
		{engine: gin.New()},
		{engine: gin.New(), config: &conf.Config{HTTPServer: conf.HTTPServerConfig{AuthType: "unsupported"}}},
		{engine: gin.New(), config: &conf.Config{HTTPServer: conf.HTTPServerConfig{AuthType: conf.AuthTypeAuthCenter}}},
	} {
		if err := Install(test.engine, test.config); err == nil {
			t.Fatal("expected invalid integration configuration error")
		}
	}
}

func TestInstallWithVerifiedAuthentication(t *testing.T) {
	config := &conf.Config{
		RunMode: conf.RunModeRelease, HTTPServer: conf.HTTPServerConfig{AuthType: conf.AuthTypeAuthCenter},
	}
	engine := gin.New()
	if err := Install(engine, config); err == nil || len(engine.Routes()) != 0 {
		t.Fatal("unverified AuthCenter must fail before registering routes")
	}
	handler, err := auth.TrustedIdentityHeaders(func(r *http.Request) error {
		if r.Header.Get("Authorization") == "Bearer gateway-secret" {
			return nil
		}
		return os.ErrPermission
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallWithAuth(engine, config, handler); err != nil {
		t.Fatal(err)
	}
	engine.GET("/business", func(c *core.Context) { c.String(http.StatusOK, auth.UserID(c)) })
	for _, token := range []string{"", "gateway-secret"} {
		request := httptest.NewRequest(http.MethodGet, "/business", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set(constants.HeaderTenantID, "tenant")
		request.Header.Set(constants.HeaderUserID, "user")
		writer := httptest.NewRecorder()
		engine.ServeHTTP(writer, request)
		if token == "" && writer.Code != http.StatusUnauthorized {
			t.Fatal("untrusted identity accepted")
		}
		if token != "" && (writer.Code != http.StatusOK || writer.Body.String() != "user") {
			t.Fatal("trusted identity not installed on business routes")
		}
	}
}

func TestInstallInReleaseModeRequiresExplicitAuthentication(t *testing.T) {
	for _, authType := range []conf.AuthType{"", conf.AuthTypeFake} {
		engine := gin.New()
		config := &conf.Config{
			RunMode: conf.RunModeRelease,
			HTTPServer: conf.HTTPServerConfig{
				AuthType: authType, MetricsEnable: true, SwaggerEnable: true,
			},
		}
		if err := Install(engine, config); err == nil || !strings.Contains(err.Error(), "release mode") {
			t.Fatalf("AuthType %q: expected release authentication error, got %v", authType, err)
		}
		if len(engine.Routes()) != 0 {
			t.Fatalf("AuthType %q: failed install registered %v", authType, engine.Routes())
		}
		handler := auth.BearerTokens(map[string]string{"custom-credential": "custom-user"})
		if err := InstallWithAuth(engine, config, handler); err != nil {
			t.Fatalf("AuthType %q: explicit authentication rejected: %v", authType, err)
		}
		engine.GET("/business", func(c *core.Context) { c.String(http.StatusOK, auth.UserID(c)) })
		request := httptest.NewRequest(http.MethodGet, "/business", nil)
		request.Header.Set("Authorization", "Bearer custom-credential")
		writer := httptest.NewRecorder()
		engine.ServeHTTP(writer, request)
		if writer.Code != http.StatusOK || writer.Body.String() != "custom-user" {
			t.Errorf("AuthType %q: status=%d body=%s", authType, writer.Code, writer.Body.String())
		}
	}
}

func TestInstallPprofRequiresSeparateListenerInReleaseMode(t *testing.T) {
	for _, test := range []struct {
		name, admin string
		mode        string
		wantPublic  bool
		wantError   bool
	}{
		{name: "release without admin", mode: conf.RunModeRelease, wantError: true},
		{name: "release with admin", mode: conf.RunModeRelease, admin: "127.0.0.1:9090"},
		{name: "debug with public pprof", mode: conf.RunModeDebug, wantPublic: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := &conf.Config{
				RunMode:    test.mode,
				HTTPServer: conf.HTTPServerConfig{PprofEnable: true, AdminListen: test.admin},
			}
			engine := gin.New()
			err := InstallWithAuth(engine, config, func(c *core.Context) { c.Next() })
			if test.wantError {
				if err == nil ||
					!strings.Contains(err.Error(), "HTTPServer.AdminListen in release mode") ||
					len(engine.Routes()) != 0 {
					t.Fatalf(
						"expected pprof installation to fail before installing routes: %v, %v",
						err,
						engine.Routes(),
					)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			check := func(engine *core.Engine, want int) {
				t.Helper()
				writer := httptest.NewRecorder()
				engine.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/pprof/", nil))
				if writer.Code != want {
					t.Fatalf("pprof status = %d, want %d", writer.Code, want)
				}
			}
			if test.wantPublic {
				check(engine, http.StatusOK)
			} else {
				check(engine, http.StatusNotFound)
				admin := gin.New()
				if err := httpdiag.InstallAdmin(admin, config.HTTPServer); err != nil {
					t.Fatal(err)
				}
				check(admin, http.StatusOK)
			}
		})
	}
}

func TestInstallReturnsClearErrorWhenDiagnosticProviderMissing(t *testing.T) {
	origMetrics := httpdiag.Metrics()
	origSwagger := httpdiag.Swagger()
	t.Cleanup(func() {
		httpdiag.RegisterMetrics(origMetrics)
		httpdiag.RegisterSwagger(origSwagger)
	})

	httpdiag.RegisterMetrics(nil)
	err := InstallWithAuth(gin.New(), &conf.Config{
		RunMode:    conf.RunModeTest,
		HTTPServer: conf.HTTPServerConfig{MetricsEnable: true},
	}, func(c *core.Context) { c.Next() })
	if err == nil || !strings.Contains(err.Error(), "server-go/metrics") {
		t.Fatalf("expected missing metrics provider error, got %v", err)
	}
	httpdiag.RegisterMetrics(origMetrics)

	httpdiag.RegisterSwagger(nil)
	err = InstallWithAuth(gin.New(), &conf.Config{
		RunMode:    conf.RunModeTest,
		HTTPServer: conf.HTTPServerConfig{SwaggerEnable: true},
	}, func(c *core.Context) { c.Next() })
	if err == nil || !strings.Contains(err.Error(), "server-go/swagger") {
		t.Fatalf("expected missing swagger provider error, got %v", err)
	}
}
