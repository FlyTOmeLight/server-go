package sdk

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"resty.dev/v3"

	"github.com/FlyTOmeLight/server-go/constants"
)

func TestClientTimeoutBoundsStreamingResponseWithLongerParentDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/stream", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client, err := NewClientWithConfig(&Config{Endpoint: server.URL, Timeout: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	response, err := client.R().SetContext(ctx).SetResponseDoNotParse(true).Get("/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode() != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode())
	}
	if _, err := io.ReadAll(response.Body); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("stream read error = %v, parent context error = %v", err, ctx.Err())
	}
}

func TestClonePreservesSettingsAndResourceOwnership(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" ||
			r.Header.Get(constants.HeaderRequestID) != "clone-id" {
			t.Errorf("clone lost authentication or request middleware: headers=%v", r.Header)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	config := &Config{
		Endpoint:    server.URL,
		Timeout:     3,
		Retry:       2,
		Credentials: &Credentials{AuthType: AuthTypeAPIKey, APIKey: "token"},
	}
	client, err := NewClientWithConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	clone := client.Clone()
	request := clone.R()
	if request.Timeout != 3*time.Second || request.RetryCount != 2 ||
		clone.http.Transport() != client.http.Transport() {
		t.Fatal("clone lost timeout, retry or transport")
	}
	config.Credentials.APIKey = "changed"
	clone.Config.Credentials.APIKey = "clone"
	if client.Config.Credentials.APIKey != "token" {
		t.Fatal("client config aliases caller or clone credentials")
	}
	if err := clone.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), constants.KeyRequestID, "clone-id")
	if _, err := request.SetContext(ctx).Get("/"); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClientDoesNotExposeRestyMutators(t *testing.T) {
	client := reflect.TypeFor[*Client]()
	for _, name := range []string{"SetBaseURL", "SetTimeout", "SetTransport", "AddRequestMiddleware"} {
		if _, ok := client.MethodByName(name); ok {
			t.Errorf("Client exposes %s", name)
		}
	}
}

func TestClientRequestTimeout(t *testing.T) {
	for _, test := range []struct {
		name      string
		timeout   int
		noTimeout bool
		want      time.Duration
	}{
		{name: "default", want: 30 * time.Second},
		{name: "custom", timeout: 5, want: 5 * time.Second},
		{name: "disabled", noTimeout: true},
		{name: "disabled overrides custom", timeout: 5, noTimeout: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, err := NewClientWithConfig(&Config{
				Endpoint: "http://localhost", Timeout: test.timeout, NoTimeout: test.noTimeout,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if got := client.R().Timeout; got != test.want {
				t.Fatalf("request timeout = %v, want %v", got, test.want)
			}
		})
	}
}

func TestNewClientRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name        string
		config      *Config
		unsupported bool
	}{
		{name: "nil"},
		{name: "empty endpoint", config: &Config{}},
		{name: "relative endpoint", config: &Config{Endpoint: "localhost"}},
		{name: "negative retry", config: &Config{Endpoint: "http://localhost", Retry: -1}},
		{name: "relative proxy", config: &Config{Endpoint: "http://localhost", ProxyURL: "localhost:8080"}},
		{
			name:   "missing proxy scheme",
			config: &Config{Endpoint: "http://localhost", ProxyURL: "//localhost:8080"},
		},
		{name: "missing proxy host", config: &Config{Endpoint: "http://localhost", ProxyURL: "http://:8080"}},
		{name: "malformed proxy", config: &Config{Endpoint: "http://localhost", ProxyURL: "http://%"}},
		{
			name:   "unsupported proxy scheme",
			config: &Config{Endpoint: "http://localhost", ProxyURL: "ftp://localhost"},
		},
		{
			name: "empty API key",
			config: &Config{
				Endpoint:    "http://localhost",
				Credentials: &Credentials{AuthType: AuthTypeAPIKey},
			},
		},
		{
			name: "unknown auth",
			config: &Config{
				Endpoint:    "http://localhost",
				Credentials: &Credentials{AuthType: "unknown"},
			},
			unsupported: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client, err := NewClientWithConfig(test.config)
			if err == nil || client != nil {
				t.Fatalf("got client=%v err=%v", client, err)
			}
			if test.unsupported && !errors.Is(err, ErrUnsupportedAuth) {
				t.Fatalf("expected unsupported authentication error, got %v", err)
			}
		})
	}
}

func TestNewClientAcceptsSupportedProxySchemes(t *testing.T) {
	for _, proxy := range []string{"http://localhost:8080", "https://localhost:443", "socks5://localhost:1080"} {
		t.Run(proxy, func(t *testing.T) {
			client, err := NewClientWithConfig(&Config{Endpoint: "http://localhost", ProxyURL: proxy})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if got := client.http.ProxyURL(); got == nil || got.String() != proxy {
				t.Fatalf("proxy = %v, want %s", got, proxy)
			}
		})
	}
}

func TestCloseNilClient(t *testing.T) {
	var client *Client
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClientPropagatesRequestID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header()[constants.HeaderRequestID] = r.Header.Values(constants.HeaderRequestID)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewClientWithConfig(&Config{Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, test := range []struct {
		name      string
		contextID any
		explicit  bool
		verbatim  bool
		want      string
	}{
		{name: "context ID", contextID: "inbound", want: "inbound"},
		{name: "explicit header", contextID: "inbound", explicit: true, want: "override"},
		{name: "explicit empty header", contextID: "inbound", explicit: true},
		{name: "verbatim header", contextID: "inbound", explicit: true, verbatim: true, want: "override"},
		{name: "empty context ID", contextID: ""},
		{name: "wrong context value type", contextID: 123},
		{name: "no context ID"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := client.R()
			if test.contextID != nil {
				request.SetContext(
					context.WithValue(context.Background(), constants.KeyRequestID, test.contextID),
				)
			}
			if test.verbatim {
				request.SetHeaderVerbatim("request-id", test.want)
			} else if test.explicit {
				request.SetHeader("request-id", test.want)
			}
			response, err := request.Get("/")
			if err != nil {
				t.Fatal(err)
			}
			got := response.Header().Values(constants.HeaderRequestID)
			wantCount := 0
			if test.want != "" || test.explicit {
				wantCount = 1
			}
			if len(got) != wantCount || response.Header().Get(constants.HeaderRequestID) != test.want {
				t.Fatalf(
					"downstream request ID = %q, want %q (explicit = %v)",
					got,
					test.want,
					test.explicit,
				)
			}
		})
	}
}

func TestClientPropagatesTraceContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, key := range []string{"traceparent", "tracestate", "baggage", constants.HeaderRequestID} {
			for _, value := range r.Header.Values(key) {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	client, err := NewClientWithConfig(&Config{Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	previous := otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTextMapPropagator(previous) })
	state, err := trace.ParseTraceState("vendor=value")
	if err != nil {
		t.Fatal(err)
	}
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1},
		SpanID:     trace.SpanID{2},
		TraceFlags: trace.FlagsSampled,
		TraceState: state,
	})
	ctx := trace.ContextWithSpanContext(
		context.WithValue(context.Background(), constants.KeyRequestID, "request-1"),
		parent,
	)
	values, err := baggage.Parse("team=platform")
	if err != nil {
		t.Fatal(err)
	}
	ctx = baggage.ContextWithBaggage(ctx, values)
	for _, test := range []struct {
		name       string
		ctx        context.Context
		propagator propagation.TextMapPropagator
		trace      bool
		baggage    string
	}{
		{name: "empty global fields", ctx: ctx, propagator: propagation.NewCompositeTextMapPropagator(), trace: true, baggage: ""},
		{name: "configured global", ctx: ctx, propagator: propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}), trace: true, baggage: "team=platform"},
		{name: "no active span", ctx: context.Background(), propagator: propagation.TraceContext{}, trace: false, baggage: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			otel.SetTextMapPropagator(test.propagator)
			response, err := client.R().SetContext(test.ctx).Get("/")
			if err != nil {
				t.Fatal(err)
			}
			headers := response.Header()
			if headers.Get("baggage") != test.baggage {
				t.Fatalf("unexpected baggage: %v", headers)
			}
			received := propagation.TraceContext{}.Extract(
				context.Background(),
				propagation.HeaderCarrier(headers),
			)
			span := trace.SpanContextFromContext(received)
			if !test.trace {
				if headers.Get("traceparent") != "" || headers.Get("tracestate") != "" {
					t.Fatalf("unexpected trace headers: %v", headers)
				}
				return
			}
			if !span.Equal(parent.WithRemote(true)) ||
				headers.Get(constants.HeaderRequestID) != "request-1" {
				t.Fatalf("unexpected propagated headers: %v", headers)
			}
		})
	}
}

func TestClientRetriesOnlyIdempotentRequests(t *testing.T) {
	for _, test := range []struct {
		name, method, path, key, token string
		attempts                       int32
	}{
		{name: "GET", method: http.MethodGet, attempts: 2},
		{name: "HEAD", method: http.MethodHead, attempts: 2},
		{name: "OPTIONS", method: http.MethodOptions, attempts: 2},
		{name: "PUT", method: http.MethodPut, attempts: 2},
		{name: "DELETE", method: http.MethodDelete, attempts: 2},
		{name: "TRACE", method: http.MethodTrace, attempts: 1},
		{name: "plain POST", method: http.MethodPost, attempts: 1},
		{name: "plain PATCH", method: http.MethodPatch, attempts: 1},
		{name: "POST with query parameter", method: http.MethodPost, token: "token", attempts: 2},
		{name: "PATCH with URL token", method: http.MethodPatch, path: "/?clientToken=token", attempts: 2},
		{name: "POST with idempotency key", method: http.MethodPost, key: "token", attempts: 2},
		{name: "POST with empty credentials", method: http.MethodPost, path: "/?clientToken=", key: " ", attempts: 1},
		{name: "POST with empty first token", method: http.MethodPost, path: "/?clientToken=", token: "token", attempts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if attempts.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()
			client, err := NewClientWithConfig(&Config{Endpoint: server.URL, Retry: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			request := client.R().SetRetryDelayStrategy(resty.RetryConstantDelayStrategy(time.Millisecond))
			if test.token != "" {
				request.SetQueryParam(constants.QueryClientToken, test.token)
			}
			if test.key != "" {
				request.SetHeader("Idempotency-Key", test.key)
			}
			path := test.path
			if path == "" {
				path = "/"
			}
			if _, err := request.Execute(test.method, path); err != nil {
				t.Fatal(err)
			}
			if got := attempts.Load(); got != test.attempts {
				t.Fatalf("attempts = %d, want %d", got, test.attempts)
			}
		})
	}
}
