package swagger

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	core "github.com/FlyTOmeLight/server-go/pkg"
)

func TestSwaggerHandlersCapturePrefix(t *testing.T) {
	original := DocPrefix
	t.Cleanup(func() { DocPrefix = original })
	const fallbackPrefix = "swagger-fallback"
	DocPrefix = fallbackPrefix
	fallback := SwaggerWithPrefix("")
	DocPrefix = "swagger-legacy"
	for _, prefix := range []string{"swagger-first", "swagger-second", fallbackPrefix, DocPrefix} {
		Register(prefix, []byte(`{"title":"`+prefix+`"}`))
	}
	handlers := []struct {
		name, prefix string
		handler      core.HandlerFunc
	}{
		{name: "first", prefix: "swagger-first", handler: SwaggerWithPrefix("swagger-first")},
		{name: "second", prefix: "swagger-second", handler: SwaggerWithPrefix("swagger-second")},
		{name: "empty", prefix: fallbackPrefix, handler: fallback},
		{name: "legacy", prefix: DocPrefix, handler: Swagger()},
	}
	DocPrefix = "other-instance"
	for _, test := range handlers {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			engine := gin.New()
			path := "/" + test.name + "/swagger/"
			engine.GET(path+"*any", test.handler)

			doc := httptest.NewRecorder()
			engine.ServeHTTP(doc, httptest.NewRequest(http.MethodGet, path+"doc.json", nil))
			if want := `{"title":"` + test.prefix + `"}`; doc.Code != http.StatusOK ||
				doc.Body.String() != want {
				t.Fatalf("doc.json = HTTP %d %s, want %s", doc.Code, doc.Body, want)
			}

			for _, assetTest := range []struct {
				file     string
				wantCode int
				contains string
			}{
				{file: "index.html", wantCode: http.StatusOK, contains: "<div id=\"swagger-ui\">"},
				{file: "swagger-initializer.js", wantCode: http.StatusOK, contains: "url: \"doc.json\""},
				{file: "index.css", wantCode: http.StatusOK, contains: "box-sizing"},
				{file: "swagger-ui.css", wantCode: http.StatusOK},
				{file: "nonexistent.txt", wantCode: http.StatusNotFound},
			} {
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path+assetTest.file, nil))
				if rec.Code != assetTest.wantCode {
					t.Fatalf("%s = HTTP %d, want %d", assetTest.file, rec.Code, assetTest.wantCode)
				}
				if assetTest.contains != "" &&
					!strings.Contains(rec.Body.String(), assetTest.contains) {
					t.Fatalf("%s missing %q", assetTest.file, assetTest.contains)
				}
			}

			methodEngine := gin.New()
			methodEngine.Any(path+"*any", test.handler)
			post := httptest.NewRecorder()
			methodEngine.ServeHTTP(post, httptest.NewRequest(http.MethodPost, path+"index.html", nil))
			if post.Code != http.StatusMethodNotAllowed {
				t.Fatalf("POST = HTTP %d, want 405", post.Code)
			}
		})
	}
}

func TestSwaggerUnregisteredDocReturns500(t *testing.T) {
	engine := gin.New()
	engine.GET("/swagger/*any", SwaggerWithPrefix("never-registered-doc"))
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("HTTP %d, want 500", rec.Code)
	}
}
