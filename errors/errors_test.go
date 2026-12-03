package errors

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/constants"
)

func TestWrapAndWithMessage(t *testing.T) {
	original := &Error{Status: http.StatusNotFound, Code: "Missing", Message: "gone"}
	plain := &os.PathError{Op: "open", Path: "object", Err: os.ErrNotExist}
	for _, test := range []struct {
		name          string
		wrap          func(error, string) error
		frameworkText string
	}{
		{name: "Wrap", wrap: Wrap, frameworkText: "request failed gone"},
		{name: "WithMessage", wrap: WithMessage, frameworkText: "request failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, test.wrap(nil, "request failed"))

			frameworkErr := test.wrap(original, "request failed")
			require.EqualError(t, frameworkErr, test.frameworkText)
			require.ErrorIs(t, frameworkErr, original)
			var detail *Error
			require.ErrorAs(t, frameworkErr, &detail)
			require.Equal(t, original.Code, detail.Code)
			require.Equal(t, original.Status, detail.Status)

			plainErr := test.wrap(plain, "request failed")
			require.EqualError(t, plainErr, "request failed: "+plain.Error())
			require.ErrorIs(t, plainErr, plain)
			require.ErrorIs(t, plainErr, os.ErrNotExist)
			var pathErr *os.PathError
			require.ErrorAs(t, plainErr, &pathErr)
			require.Same(t, plain, pathErr)
		})
	}
}

func TestWrappedFrameworkErrors(t *testing.T) {
	original := &Error{
		Status:     http.StatusNotFound,
		StatusCode: 100404,
		Code:       "Missing",
		Message:    "gone",
		RequestID:  "upstream",
	}
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "standard wrapping", err: fmt.Errorf("load object: %w", original)},
		{name: "joined", err: errors.Join(errors.New("additional failure"), original)},
		{name: "framework wrap", err: Wrap(fmt.Errorf("load object: %w", original), "request failed")},
		{name: "framework message", err: WithMessage(fmt.Errorf("load object: %w", original), "object unavailable")},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !IsStatusCode(test.err, 404) || !IsCode(test.err, "Missing") ||
				!errors.Is(test.err, original) {
				t.Fatal("framework error identity was lost")
			}
			detail := New(test.err)
			if detail == original || detail.Status != 404 || detail.StatusCode != 100404 ||
				detail.Code != "Missing" ||
				detail.RequestID != "upstream" || !errors.Is(detail, original) {
				t.Fatalf("normalized error: %#v", detail)
			}
			engine := gin.New()
			engine.Use(ErrorHandler(&conf.Config{}))
			engine.GET("/", func(c *gin.Context) { _ = c.Error(test.err) })
			writer := httptest.NewRecorder()
			engine.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/", nil))
			var response Error
			if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if writer.Code != 404 || response.Code != "Missing" || response.StatusCode != 100404 {
				t.Fatalf("HTTP error: %d %s", writer.Code, writer.Body)
			}
			if original.RequestID != "upstream" || original.Message != "gone" {
				t.Fatal("HTTP normalization mutated original error")
			}
		})
	}
	if Wrap(nil, "context") != nil || WithMessage(nil, "context") != nil {
		t.Fatal("wrapping nil must preserve success")
	}
}

func TestWrappedInternalErrorsDoNotExposeDetails(t *testing.T) {
	err := fmt.Errorf("private operation: %w", NewError(500, "InternalError", "private database detail"))
	if normalized := New(err); normalized.Message != ErrorInternalError.Error() {
		t.Fatalf("internal details exposed: %s", normalized.Message)
	}
	if normalized := normalize(err, true); normalized.Message != err.Error() {
		t.Fatal("debug normalization lost error context")
	}
}

func TestIsStatusCode(t *testing.T) {
	type args struct {
		err        error
		targetCode int
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "server-go error",
			args: args{
				err:        ErrorResourceNotFound,
				targetCode: http.StatusNotFound,
			},
			want: true,
		},
		{
			name: "std error",
			args: args{
				err:        errors.New("std error"),
				targetCode: http.StatusNotFound,
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equalf(
				t,
				tt.want,
				IsStatusCode(tt.args.err, tt.args.targetCode),
				"IsStatusCode(%v, %v)",
				tt.args.err,
				tt.args.targetCode,
			)
		})
	}
}

func TestError(t *testing.T) {
	err := NewError(400, "ErrorCode", "this is an error message")
	require.NotNil(t, err)
	newErr := New(err)
	require.NotNil(t, newErr)
	require.Equal(t, 400, newErr.Status)
	newErr.SetStatusCode(0)
	require.Equal(t, 400, newErr.StatusCode)

	err = NewError(400, "ErrorCode", "this is an error message")
	require.NotNil(t, err)
	newErr = New(err)
	require.NotNil(t, newErr)
	require.Equal(t, 400, newErr.Status)
	newErr.SetStatusCode(345)
	require.Equal(t, 345400, newErr.StatusCode)
}

func TestErrorCompletionPolicies(t *testing.T) {
	for _, test := range []struct {
		name, path                                            string
		auto, console, exempt, immediate, written, statusOnly bool
		status                                                int
	}{
		{name: "queued", path: "/example/api/create", status: 422},
		{name: "immediate", path: "/example/api/create", immediate: true, status: 422},
		{name: "auto queued", path: "/example/api/create", auto: true, status: 200},
		{name: "auto immediate", path: "/example/api/create", auto: true, immediate: true, status: 200},
		{name: "auto exempt", path: "/example/api/create", auto: true, exempt: true, immediate: true, status: 422},
		{name: "console", path: "/example/api/create", auto: true, console: true, immediate: true, status: 422},
		{name: "unmatched", path: "/example/internal/create", auto: true, immediate: true, status: 422},
		{name: "status without body", path: "/example/api/create", auto: true, statusOnly: true, status: 200},
		{name: "already streaming", path: "/example/api/create", auto: true, immediate: true, written: true, status: 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := &conf.Config{AppName: "example", AppCode: 731, HTTPServer: conf.HTTPServerConfig{
				AltoHandlerAPIError: test.auto, ConsoleEnable: test.console,
			}}
			if test.exempt {
				config.HTTPServer.AllowAPIPathNoHandlerAPIError = []string{"/example/api/create"}
			}
			engine := gin.New()
			engine.Use(func(c *gin.Context) {
				c.Next()
				want := http.StatusUnprocessableEntity
				if test.written {
					want = http.StatusOK
				}
				if c.Writer.Status() != want {
					t.Errorf("logical status = %d, want %d", c.Writer.Status(), want)
				}
			})
			engine.Use(ErrorHandler(config))
			engine.GET(test.path, func(c *gin.Context) {
				if test.statusOnly {
					c.Status(200)
				}
				if test.written {
					c.String(200, "event:message\n\n")
				}
				err := NewError(422, "InvalidInput", "invalid input")
				if test.immediate {
					AbortWithError(c, err)
				} else {
					_ = c.Error(err)
				}
			})
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			request.Header.Set(constants.HeaderRequestID, "request-123")
			writer := httptest.NewRecorder()
			engine.ServeHTTP(writer, request)
			if writer.Code != test.status {
				t.Fatalf("status=%d body=%s", writer.Code, writer.Body)
			}
			if test.written {
				if writer.Body.String() != "event:message\n\n" {
					t.Fatal("error appended to stream")
				}
				return
			}
			var result Error
			if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Code != "InvalidInput" || result.StatusCode != 731422 ||
				result.RequestID != "request-123" {
				t.Fatalf("error contract: %#v", result)
			}
		})
	}
}

func TestErrorCompletionUsesContextRequestIDAndDefaultsStatus(t *testing.T) {
	engine := gin.New()
	engine.Use(ErrorHandler(&conf.Config{AppCode: 731}))
	engine.GET("/", func(c *gin.Context) {
		c.Set(constants.KeyRequestID, "context-request-id")
		AbortWithError(c, &Error{Code: "UnspecifiedStatus", Message: "missing status"})
	})
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(constants.HeaderRequestID, "header-request-id")
	writer := httptest.NewRecorder()
	engine.ServeHTTP(writer, request)
	if writer.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", writer.Code, writer.Body)
	}
	var result Error
	if err := json.Unmarshal(writer.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Code != "UnspecifiedStatus" || result.StatusCode != 731500 ||
		result.RequestID != "context-request-id" {
		t.Errorf("error contract: %#v", result)
	}
}
