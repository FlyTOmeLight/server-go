package sdk

import (
	"context"
	"io"
	"net/http"
	"time"

	"resty.dev/v3"
)

type requestDeadlineKey struct{}

// Resty skips its timeout when the caller supplies a deadline. Carry an
// earlier deadline on the HTTP request without changing the caller's context.
func boundRequestDeadline(_ *resty.Client, request *resty.Request) error {
	ctx := request.Context()
	if parentDeadline, ok := ctx.Deadline(); ok && request.Timeout > 0 {
		deadline := time.Now().Add(request.Timeout)
		if deadline.Before(parentDeadline) {
			request.RawRequest = request.RawRequest.WithContext(
				context.WithValue(ctx, requestDeadlineKey{}, deadline),
			)
		}
	}
	return nil
}

type timeoutTransport struct{ http.RoundTripper }

func (t timeoutTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	deadline, ok := request.Context().Value(requestDeadlineKey{}).(time.Time)
	if !ok {
		return t.RoundTripper.RoundTrip(request)
	}
	// Redirect hops share the same deadline. Each hop owns its cancellation
	// so closing an intermediate response cannot interrupt the next hop.
	ctx, cancel := context.WithTimeout(request.Context(), time.Until(deadline))
	response, err := t.RoundTripper.RoundTrip(request.WithContext(ctx))
	if err != nil || response == nil || response.Body == nil {
		cancel()
		return response, err
	}
	response.Body = &timeoutBody{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

func (t timeoutTransport) CloseIdleConnections() {
	if transport, ok := t.RoundTripper.(interface{ CloseIdleConnections() }); ok {
		transport.CloseIdleConnections()
	}
}

type timeoutBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *timeoutBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}
