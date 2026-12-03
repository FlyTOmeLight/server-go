package middleware

import (
	"context"
	"crypto/sha256"
	stderr "errors"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/constants"
	"github.com/FlyTOmeLight/server-go/errors"
	"github.com/FlyTOmeLight/server-go/idempotence"
	"github.com/FlyTOmeLight/server-go/internal/httpbody"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

// Idempotence caches JSON POST responses carrying an idempotency token. Install
// after all authentication and authorization middleware, before business handlers.
// Successful responses and terminal execution failures are retained.
// Identities must come from verified Gin context keys; requests without a verified
// identity do not use the cache.
func Idempotence(controller *idempotence.Controller) core.HandlerFunc {
	return Idempotent(controller, func(c *core.Context) { c.Next() })
}

// IdempotenceWithStore applies idempotence using the supplied store.
func IdempotenceWithStore(store idempotence.Store) core.HandlerFunc {
	return IdempotentWithStore(store, func(c *core.Context) { c.Next() })
}

// IdempotentWithStore wraps the final endpoint handler using the supplied store.
// Stores can supply a positive MaxBodyBytes() limit. Otherwise it uses 1 MiB.
func IdempotentWithStore(store idempotence.Store, next core.HandlerFunc) core.HandlerFunc {
	maxBodyBytes := idempotence.DefaultMaxBodyBytes
	if limited, ok := store.(interface{ MaxBodyBytes() int }); ok {
		if limit := limited.MaxBodyBytes(); limit > 0 {
			maxBodyBytes = limit
		}
	}
	return func(c *core.Context) {
		clientToken := c.Query(constants.QueryClientToken)
		if clientToken == "" {
			clientToken = strings.TrimSpace(c.GetHeader("Idempotency-Key"))
		}
		mediaType, _, _ := mime.ParseMediaType(c.GetHeader(constants.HeaderContentType))
		tenantID := c.GetString(constants.KeyTenantID)
		userID := c.GetString(constants.KeyUserID)
		if clientToken == "" || c.Request.Method != http.MethodPost || mediaType != constants.ContentTypeJSON ||
			userID == "" {
			next(c)
			return
		}
		if store == nil {
			errors.AbortWithError(
				c,
				errors.NewError(
					http.StatusServiceUnavailable,
					"IdempotenceUnavailable",
					"idempotence controller is not configured",
				),
			)
			return
		}
		body, err := httpbody.Read(c)
		if err != nil {
			errors.AbortWithError(c, err)
			return
		}
		// Query parameters (including the token) and content type are part of
		// the request fingerprint, while the operation key uses the actual path.
		fingerprint := sha256.Sum256(
			append([]byte(c.Request.URL.RequestURI()+"\x00"+mediaType+"\x00"), body...),
		)
		key := idempotence.Key{
			TenantID:  tenantID,
			UserID:    userID,
			ProjectID: c.GetString(constants.KeyProjectID),
			Operation: c.Request.Method + " " + c.Request.URL.Path,
			Token:     clientToken,
		}
		executed := false
		response, err := store.Do(
			c.Request.Context(),
			key,
			fingerprint,
			func() (idempotence.Response, error) {
				executed = true
				writer := &idempotenceWriter{ResponseWriter: c.Writer, maxBodyBytes: maxBodyBytes}
				original := c.Writer
				c.Writer = writer
				defer func() { c.Writer = original }()
				next(c)
				if lastErr := c.Errors.Last(); lastErr != nil {
					return idempotence.Response{}, lastErr.Err
				}
				writer.WriteHeaderNow()
				if responseTruncated(writer.ResponseWriter) {
					writer.nonReplayable = true
					writer.body = nil
				}
				return idempotence.Response{
					Status:        writer.Status(),
					Header:        writer.header,
					Body:          writer.body,
					NonReplayable: writer.nonReplayable,
				}, nil
			},
		)
		if executed {
			// The original request has already written or queued its response.
			return
		}
		if err == nil && response.NonReplayable {
			err = idempotence.ErrResponseNotReplayable
		}
		if err != nil {
			switch {
			case stderr.Is(err, idempotence.ErrConflict):
				errors.AbortWithError(c, errors.ErrorIdempotentParameterMismatch)
			case stderr.Is(err, idempotence.ErrExecutionFailed):
				errors.AbortWithError(
					c,
					errors.NewError(
						http.StatusConflict,
						"IdempotentOutcomeUnknown",
						idempotence.ErrExecutionFailed.Error(),
					),
				)
			case stderr.Is(err, idempotence.ErrResponseNotReplayable):
				errors.AbortWithError(
					c,
					errors.NewError(
						http.StatusConflict,
						"IdempotentResponseNotReplayable",
						idempotence.ErrResponseNotReplayable.Error(),
					),
				)
			case stderr.Is(err, context.Canceled), stderr.Is(err, context.DeadlineExceeded):
				errors.AbortWithError(
					c,
					errors.NewError(
						http.StatusRequestTimeout,
						"IdempotenceWaitCanceled",
						err.Error(),
					),
				)
			case stderr.Is(err, idempotence.ErrClosed), stderr.Is(err, idempotence.ErrCapacity):
				errors.AbortWithError(
					c,
					errors.NewError(
						http.StatusServiceUnavailable,
						"IdempotenceUnavailable",
						err.Error(),
					),
				)
			default:
				errors.AbortWithError(c, err)
			}
			return
		}
		copyIdempotenceHeaders(c.Writer.Header(), response.Header)
		c.Status(response.Status)
		_, _ = c.Writer.Write(response.Body)
		c.Abort()
	}
}

func responseTruncated(writer http.ResponseWriter) bool {
	for {
		if capture, ok := writer.(interface{ ResponseTruncated() bool }); ok && capture.ResponseTruncated() {
			return true
		}
		wrapper, ok := writer.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		writer = wrapper.Unwrap()
	}
}

func copyIdempotenceHeaders(destination, source http.Header) {
	for name, values := range source {
		name = http.CanonicalHeaderKey(name)
		switch {
		case name == http.CanonicalHeaderKey(constants.HeaderRequestID), name == "Date", name == "Set-Cookie",
			strings.HasPrefix(name, "Access-Control-"):
		case name == "Vary":
			for _, value := range values {
				if !slices.Contains(destination.Values(name), value) {
					destination.Add(name, value)
				}
			}
		default:
			destination[name] = slices.Clone(values)
		}
	}
}

type idempotenceWriter struct {
	gin.ResponseWriter
	body          []byte
	header        http.Header
	maxBodyBytes  int
	nonReplayable bool
}

func (w *idempotenceWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *idempotenceWriter) WriteHeaderNow() {
	if w.header == nil {
		w.header = make(http.Header)
		copyIdempotenceHeaders(w.header, w.Header())
	}
	w.ResponseWriter.WriteHeaderNow()
}

func (w *idempotenceWriter) Write(data []byte) (int, error) {
	w.WriteHeaderNow()
	n, err := w.ResponseWriter.Write(data)
	if w.canCapture(n) {
		w.body = append(w.body, data[:n]...)
	}
	return n, err
}

func (w *idempotenceWriter) WriteString(data string) (int, error) {
	w.WriteHeaderNow()
	n, err := w.ResponseWriter.WriteString(data)
	if w.canCapture(n) {
		w.body = append(w.body, data[:n]...)
	}
	return n, err
}

func (w *idempotenceWriter) canCapture(size int) bool {
	if w.nonReplayable {
		return false
	}
	if size > w.maxBodyBytes-len(w.body) {
		w.nonReplayable = true
		w.body = nil
		return false
	}
	return true
}

// Idempotent wraps the final endpoint handler so preceding route-level
// authentication and authorization always execute, including on cache hits.
func Idempotent(controller *idempotence.Controller, handler core.HandlerFunc) core.HandlerFunc {
	if controller == nil {
		return IdempotentWithStore(nil, handler)
	}
	return IdempotentWithStore(controller, handler)
}
