package core_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	core "github.com/FlyTOmeLight/server-go/pkg"
)

func TestGinFacade(t *testing.T) {
	handler := func(c *core.Context) {
		c.JSON(http.StatusAccepted, core.H{"state": "ready"})
	}
	engine := core.NewEngine()
	engine.GET("/", handler)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusAccepted || recorder.Body.String() != `{"state":"ready"}` {
		t.Fatalf("engine response = %d %s", recorder.Code, recorder.Body)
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
