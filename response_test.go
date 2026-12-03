package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/errors"
)

func TestAbortWithNilOnlyAborts(t *testing.T) {
	engine := gin.New()
	engine.Use(errors.ErrorHandler(nil))
	engine.GET("/", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
		Abort(c, nil)
		if !c.IsAborted() || len(c.Errors) != 0 {
			t.Errorf("aborted=%v errors=%v", c.IsAborted(), c.Errors)
		}
	}, func(*gin.Context) {
		t.Error("aborted handler chain continued")
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
		t.Fatalf("response = %d %q", recorder.Code, recorder.Body)
	}
}
