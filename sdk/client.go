package sdk

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"resty.dev/v3"

	"github.com/FlyTOmeLight/server-go/constants"
)

const AuthTypeAPIKey = "api_key"

const defaultTimeout = 30 * time.Second

var ErrUnsupportedAuth = errors.New("SDK authentication mode is not implemented")

type Credentials struct {
	AuthType string
	APIKey   string
}

type Config struct {
	// Endpoint Client访问地址，可以带URLPath，例如：http://0.0.0.0:80/v1
	Endpoint string

	ProxyURL string
	Retry    int

	// Timeout is the request timeout in seconds. Zero defaults to 30 seconds.
	Timeout int

	// NoTimeout disables the request timeout, including an explicit Timeout.
	NoTimeout bool

	Credentials *Credentials
}

// Client sends HTTP requests using Resty's Request and Response types as its
// long-term HTTP contract.
type Client struct {
	http *resty.Client

	// Config holds the construction settings. Treat it as read-only.
	Config *Config

	borrowed  bool
	closeOnce sync.Once
	closeErr  error
}

// R creates a new request with independent request settings.
func (c *Client) R() *resty.Request {
	return c.http.R()
}

// Clone copies the configuration and borrows the original client's HTTP resources.
// Close the original client after all clones have finished using it.
func (c *Client) Clone() *Client {
	return &Client{http: c.http, Config: copyConfig(c.Config), borrowed: true}
}

// Close releases resources owned by this client. Borrowed clones do not own them.
func (c *Client) Close() error {
	if c == nil || c.http == nil || c.borrowed {
		return nil
	}
	c.closeOnce.Do(func() {
		c.closeErr = c.http.Close()
		c.http.Client().CloseIdleConnections()
	})
	return c.closeErr
}

func NewClientWithConfig(config *Config) (*Client, error) {
	if config == nil {
		return nil, errors.New("SDK config is required")
	}
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, errors.New("SDK endpoint must be an absolute HTTP or HTTPS URL")
	}
	if config.ProxyURL != "" {
		proxy, err := url.Parse(config.ProxyURL)
		if err != nil || proxy.Hostname() == "" ||
			(proxy.Scheme != "http" && proxy.Scheme != "https" && proxy.Scheme != "socks5") {
			return nil, errors.New("SDK proxy must be an absolute HTTP, HTTPS or SOCKS5 URL")
		}
	}
	if config.Timeout < 0 || config.Retry < 0 {
		return nil, errors.New("SDK timeout and retry count must not be negative")
	}
	if config.Credentials != nil {
		if config.Credentials.AuthType != AuthTypeAPIKey {
			return nil, fmt.Errorf("%w: %q", ErrUnsupportedAuth, config.Credentials.AuthType)
		}
		if config.Credentials.APIKey == "" {
			return nil, errors.New("SDK API key must not be empty")
		}
	}
	config = copyConfig(config)
	client := resty.New().SetBaseURL(config.Endpoint)
	requestMiddleware := []resty.RequestMiddleware{func(_ *resty.Client, request *resty.Request) error {
		ctx := request.Context()
		if id, ok := ctx.Value(constants.KeyRequestID).(string); ok && id != "" {
			if _, explicit := requestHeader(request.Header, constants.HeaderRequestID); !explicit {
				request.SetHeader(constants.HeaderRequestID, id)
			}
		}
		propagator := otel.GetTextMapPropagator()
		if len(propagator.Fields()) == 0 {
			propagator = propagation.TraceContext{}
		}
		propagator.Inject(ctx, propagation.HeaderCarrier(request.Header))
		return nil
	}}

	if config.ProxyURL != "" {
		client = client.SetProxy(config.ProxyURL)
	}
	if !config.NoTimeout {
		timeout := defaultTimeout
		if config.Timeout > 0 {
			timeout = time.Duration(config.Timeout) * time.Second
		}
		client.SetTimeout(timeout)
		client.SetTransport(timeoutTransport{RoundTripper: client.Transport()})
	}

	if config.Retry > 0 {
		client.SetRetryCount(config.Retry).
			SetRetryWaitTime(2*time.Second).
			SetRetryMaxWaitTime(10*time.Second).
			SetRetryAllowNonIdempotent(true).
			AddRetryConditions(resty.RetryConditionStatusTooManyRequests, resty.RetryConditionStatus5XX)
		requestMiddleware = append(requestMiddleware, func(_ *resty.Client, request *resty.Request) error {
			// Resty's retry conditions are ORed with the built-in transport checks.
			if !canRetry(request) {
				request.SetRetryCount(0)
			}
			return nil
		})
	}
	requestMiddleware = append(requestMiddleware, resty.MiddlewareRequestCreate)
	if !config.NoTimeout {
		requestMiddleware = append(requestMiddleware, boundRequestDeadline)
	}
	client.SetRequestMiddlewares(requestMiddleware...)
	if config.Credentials != nil {
		client = client.SetAuthToken(config.Credentials.APIKey)
	}

	return &Client{http: client, Config: config}, nil
}

func canRetry(request *resty.Request) bool {
	switch request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
		return true
	}
	if values, _ := requestHeader(
		request.Header,
		"Idempotency-Key",
	); len(values) > 0 &&
		strings.TrimSpace(values[0]) != "" {
		return true
	}
	// Resty appends QueryParams after the query parameters already in the URL.
	if parsed, err := url.Parse(request.URL); err == nil {
		query := parsed.Query()
		if query.Has(constants.QueryClientToken) {
			return strings.TrimSpace(query.Get(constants.QueryClientToken)) != ""
		}
	}
	return strings.TrimSpace(request.QueryParams.Get(constants.QueryClientToken)) != ""
}

func requestHeader(headers http.Header, key string) ([]string, bool) {
	if values, ok := headers[http.CanonicalHeaderKey(key)]; ok {
		return values, true
	}
	// Resty also allows callers to set header names verbatim.
	for name, values := range headers {
		if strings.EqualFold(name, key) {
			return values, true
		}
	}
	return nil, false
}

func copyConfig(config *Config) *Config {
	copied := *config
	if config.Credentials != nil {
		credentials := *config.Credentials
		copied.Credentials = &credentials
	}
	return &copied
}
