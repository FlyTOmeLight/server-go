package errors

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/constants"
	"github.com/FlyTOmeLight/server-go/logger"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

var (
	ErrorNotImplemented              = apierr.ErrorNotImplemented
	ErrorAccessDenied                = apierr.ErrorAccessDenied
	ErrorInappropriateJSON           = apierr.ErrorInappropriateJSON
	ErrorInternalError               = apierr.ErrorInternalError
	ErrorInvalidHTTPRequest          = apierr.ErrorInvalidHTTPRequest
	ErrorInvalidURI                  = apierr.ErrorInvalidURI
	ErrorMalformedJSON               = apierr.ErrorMalformedJSON
	ErrorInvalidVersion              = apierr.ErrorInvalidVersion
	ErrorOptInRequired               = apierr.ErrorOptInRequired
	ErrorRequestExpired              = apierr.ErrorRequestExpired
	ErrorIdempotentParameterMismatch = apierr.ErrorIdempotentParameterMismatch
	ErrorSignatureDoesNotMatch       = apierr.ErrorSignatureDoesNotMatch
	ErrorResourceNotFound            = apierr.ErrorResourceNotFound
	ErrorResourceIsExists            = apierr.ErrorResourceIsExists
	ErrorIncorrectString             = apierr.ErrorIncorrectString
	ErrorAPINotFound                 = apierr.ErrorAPINotFound
)

// Error 公共错误结构
type Error = apierr.Error

func NewError(status int, code string, message string) error {
	return apierr.NewError(status, code, message)
}

func NewEmptyParameter(parameterName string) error {
	return apierr.NewEmptyParameter(parameterName)
}

func NewInvalidParameter(message string) error {
	return apierr.NewInvalidParameter(message)
}

func New(err error) *Error { return apierr.New(err) }

func normalize(err error, debug bool) *Error { return apierr.Normalize(err, debug) }

// IsStatusCode check error's http status code equal to targetCode
func IsStatusCode(err error, targetCode int) bool {
	return apierr.IsStatusCode(err, targetCode)
}

func IsCode(err error, code string) bool {
	return apierr.IsCode(err, code)
}

// Wrap returns a new error with wrap message
func Wrap(err error, message string) error {
	return apierr.Wrap(err, message)
}

// WithMessage returns a new error with new message
func WithMessage(err error, message string) error {
	return apierr.WithMessage(err, message)
}

// ErrorHandler completes queued errors using the same policy as immediate failures.
func ErrorHandler(config *conf.Config) core.HandlerFunc {
	return func(c *core.Context) {
		if config != nil {
			c.Set("server.AppCode", config.AppCode)
			c.Set("server.Debug", config.RunMode == conf.RunModeDebug)
		}
		if autoHandleErrorPath(config, c.Request.URL.Path) {
			c.Writer = &statusCodeWriter{ResponseWriter: c.Writer, status: c.Writer.Status()}
		}
		c.Next()
		if lastErr := c.Errors.Last(); lastErr != nil {
			completeError(c, lastErr.Err)
		}
	}
}

func autoHandleErrorPath(config *conf.Config, path string) bool {
	if config == nil || !config.HTTPServer.AltoHandlerAPIError || config.HTTPServer.ConsoleEnable {
		return false
	}
	for _, prefix := range config.HTTPServer.AllowAPIPathNoHandlerAPIError {
		if strings.HasPrefix(path, prefix) {
			return false
		}
	}
	prefix := "/" + config.AppName + "/api"
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// statusCodeWriter sends HTTP 200 while retaining the logical status for Gin middleware.
type statusCodeWriter struct {
	gin.ResponseWriter
	status int
}

func (w *statusCodeWriter) WriteHeader(status int) {
	if status > 0 && !w.Written() {
		w.status = status
		w.ResponseWriter.WriteHeader(http.StatusOK)
	}
}

func (w *statusCodeWriter) Status() int { return w.status }

func (w *statusCodeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func AbortWithError(c *core.Context, err error) {
	if err == nil {
		return
	}
	// Preserve failure identity even when the wire policy maps its status to 200.
	// Idempotence and the outer renderer must observe the same failure.
	_ = c.Error(err)
	completeError(c, err)
}

func completeError(c *core.Context, err error) {
	c.Abort()
	if c.Writer.Written() {
		return
	}
	logger.Errorf(c, "API Error: %+v", err)
	wrong := apierr.Normalize(err, c.GetBool("server.Debug"))
	wrong.RequestID = c.GetString(constants.KeyRequestID)
	if wrong.RequestID == "" {
		wrong.RequestID = c.GetHeader(constants.HeaderRequestID)
	}
	if wrong.Status == 0 {
		wrong.Status = http.StatusInternalServerError
	}
	wrong.SetStatusCode(c.GetInt("server.AppCode"))
	c.JSON(wrong.Status, wrong)
}

func NewResourceIsExists(message string) error {
	return apierr.NewResourceIsExists(message)
}

// Abort sends a named HTTP failure using the framework error contract.
func Abort(c *core.Context, status int, code, message string) {
	AbortWithError(c, NewError(status, code, message))
}
