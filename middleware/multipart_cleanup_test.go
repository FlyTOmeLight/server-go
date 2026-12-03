package middleware

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"

	core "github.com/FlyTOmeLight/server-go/pkg"
	"github.com/FlyTOmeLight/server-go/pkg/binder"
)

func TestMultipartCleanupAfterHandlerUsesDiskFile(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TEMP", temp)
	t.Setenv("TMP", temp)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	const fileSize = 9 << 20
	if _, err := part.Write(bytes.Repeat([]byte{'a'}, fileSize)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	engine := gin.New()
	engine.Use(MultipartCleanup())
	engine.POST("/", func(c *core.Context) {
		var input struct {
			File *multipart.FileHeader `form:"file" binding:"required"`
		}
		if err := binder.Bind(c, &input).All().Error(); err != nil {
			t.Fatal(err)
		}
		files, err := os.ReadDir(temp)
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one multipart temporary file during handler: %v, %v", files, err)
		}
		file, err := input.File.Open()
		if err != nil {
			t.Fatalf("open uploaded file: %v", err)
		}
		defer file.Close()
		if n, err := io.Copy(io.Discard, file); err != nil || n != fileSize {
			t.Fatalf("read uploaded file: %d bytes, %v", n, err)
		}
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("upload status = %d", recorder.Code)
	}
	if files, err := os.ReadDir(temp); err != nil || len(files) != 0 {
		t.Fatalf("multipart temporary files after handler: %v, %v", files, err)
	}
}
