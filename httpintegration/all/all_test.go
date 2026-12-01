package all_test

import (
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/httpintegration"
	_ "github.com/FlyTOmeLight/server-go/httpintegration/all"
)

func TestAllDiagnosticsRegistered(t *testing.T) {
	engine := gin.New()
	err := httpintegration.InstallWithAuth(engine, &conf.Config{
		RunMode: conf.RunModeTest,
		HTTPServer: conf.HTTPServerConfig{
			PprofEnable:   true,
			MetricsEnable: true,
			SwaggerEnable: true,
		},
	}, func(c *gin.Context) { c.Next() })
	if err != nil {
		t.Fatal(err)
	}
	paths := make(map[string]bool)
	for _, route := range engine.Routes() {
		paths[route.Method+" "+route.Path] = true
	}
	for _, want := range []string{"GET /pprof/", "GET /metrics", "GET /swagger/*any"} {
		if !paths[want] {
			t.Errorf("missing registered diagnostic route: %s", want)
		}
	}
}
