package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/gin-gonic/gin"

	core "github.com/FlyTOmeLight/server-go/pkg"
)

func TestRateLimitEvictsLeastRecentlyUsedClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		engine := gin.New()
		if err := engine.SetTrustedProxies(nil); err != nil {
			t.Fatal(err)
		}
		engine.Use(RateLimit(RateLimitConfig{RequestsPerSecond: 1, MaxKeys: 2}))
		engine.GET("/", func(c *core.Context) { c.Status(http.StatusNoContent) })
		for _, test := range []struct {
			remote string
			status int
		}{
			{remote: "203.0.113.1:1234", status: http.StatusNoContent},
			{remote: "203.0.113.2:1234", status: http.StatusNoContent},
			{remote: "203.0.113.1:1234", status: http.StatusTooManyRequests},
			{remote: "203.0.113.3:1234", status: http.StatusNoContent},
			{remote: "203.0.113.1:1234", status: http.StatusTooManyRequests},
			{remote: "203.0.113.2:1234", status: http.StatusNoContent},
		} {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = test.remote
			engine.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("client %s: got HTTP %d, want %d", test.remote, recorder.Code, test.status)
			}
		}
	})
}
