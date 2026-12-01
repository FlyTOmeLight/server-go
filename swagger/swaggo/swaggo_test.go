package swaggo_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/swaggo/swag"

	"github.com/FlyTOmeLight/server-go/swagger"
	_ "github.com/FlyTOmeLight/server-go/swagger/swaggo"
)

func TestLegacySwaggoFallbackAndPrecedence(t *testing.T) {
	const legacyPrefix = "swaggo-bridge-legacy"
	const overridePrefix = "swaggo-bridge-override"
	if swag.GetSwagger(legacyPrefix) == nil {
		swag.Register(legacyPrefix, &swag.Spec{SwaggerTemplate: `{"title":"legacy"}`})
	}
	if swag.GetSwagger(overridePrefix) == nil {
		swag.Register(overridePrefix, &swag.Spec{SwaggerTemplate: `{"title":"swag"}`})
	}
	swagger.Register(overridePrefix, []byte(`{"title":"embedded"}`))

	for _, tc := range []struct {
		prefix, want string
	}{
		{prefix: legacyPrefix, want: `{"title":"legacy"}`},
		{prefix: overridePrefix, want: `{"title":"embedded"}`},
	} {
		engine := gin.New()
		engine.GET("/swagger/*any", swagger.SwaggerWithPrefix(tc.prefix))
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
		if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
			t.Fatalf("prefix %s: HTTP %d %s, want %s", tc.prefix, rec.Code, rec.Body.String(), tc.want)
		}
	}
}
