package core_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	core "github.com/FlyTOmeLight/server-go/pkg"
)

type wrappedWriter struct {
	core.ResponseWriter
}

func (w wrappedWriter) Write(data []byte) (int, error) {
	w.Header().Set("X-Wrapped", "yes")
	return w.ResponseWriter.Write(data)
}

func TestGinFacade(t *testing.T) {
	core.SetMode(core.TestMode)
	handler := func(c *core.Context) {
		c.JSON(http.StatusAccepted, core.H{"state": "ready"})
	}
	engine := core.NewEngine()
	engine.Use(func(c *core.Context) { c.Writer = wrappedWriter{ResponseWriter: c.Writer} })
	engine.GET("/", handler)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusAccepted || recorder.Body.String() != `{"state":"ready"}` {
		t.Fatalf("engine response = %d %s", recorder.Code, recorder.Body)
	}
	if got := recorder.Header().Get("X-Wrapped"); got != "yes" {
		t.Fatalf("wrapped response header = %q, want yes", got)
	}

	recorder = httptest.NewRecorder()
	ctx, testEngine := core.CreateTestContext(recorder)
	if testEngine == nil {
		t.Fatal("CreateTestContext returned a nil engine")
	}
	handler(ctx)
	if recorder.Code != http.StatusAccepted || recorder.Body.String() != `{"state":"ready"}` {
		t.Fatalf("test context response = %d %s", recorder.Code, recorder.Body)
	}
}
