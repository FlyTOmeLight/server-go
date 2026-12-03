package console

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/conf"
	"github.com/FlyTOmeLight/server-go/constants"
	serrors "github.com/FlyTOmeLight/server-go/errors"
	"github.com/FlyTOmeLight/server-go/idempotence"
	"github.com/FlyTOmeLight/server-go/logger"
	"github.com/FlyTOmeLight/server-go/middleware"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

func TestConsoleOversizedJSONRetainsIdempotentOutcome(t *testing.T) {
	for _, test := range []struct {
		name  string
		limit int
		gzip  bool
	}{
		{name: "default store limit", limit: idempotence.DefaultMaxBodyBytes},
		{name: "store limit above Console limit", limit: 2 * maxConsoleResponseBytes},
		{name: "gzip below store limit expands above Console limit", limit: idempotence.DefaultMaxBodyBytes, gzip: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := idempotence.NewWithOptions(idempotence.Options{MaxBodyBytes: test.limit})
			t.Cleanup(func() { _ = store.Close() })
			engine := gin.New()
			engine.Use(serrors.ErrorHandler(&conf.Config{AppCode: 731, RunMode: conf.RunModeRelease}))
			engine.POST("/example/api/*any", Reverse(nil, 731, engine))
			calls := 0
			var compressed bytes.Buffer
			if test.gzip {
				writer := gzip.NewWriter(&compressed)
				if err := json.NewEncoder(writer).
					Encode(strings.Repeat("x", maxConsoleResponseBytes)); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				if compressed.Len() >= 1<<20 || compressed.Len() >= test.limit {
					t.Fatalf("compressed fixture is too large: %d bytes", compressed.Len())
				}
			}
			engine.POST("/example/internal/v1/Create", func(c *core.Context) {
				c.Set(constants.KeyUserID, "user")
			}, middleware.Idempotent(store, func(c *core.Context) {
				calls++
				if test.gzip {
					c.Header("Content-Encoding", "gzip")
					c.Data(http.StatusOK, "application/json", compressed.Bytes())
					return
				}
				c.JSON(http.StatusCreated, strings.Repeat("x", maxConsoleResponseBytes))
			}))
			send := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(
					http.MethodPost,
					"/example/api/v1/Create",
					strings.NewReader("{}"),
				)
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Idempotency-Key", "create")
				recorder := httptest.NewRecorder()
				engine.ServeHTTP(recorder, req)
				return recorder
			}
			if first := send(); first.Code != http.StatusBadGateway {
				t.Fatalf("first response status = %d, want 502", first.Code)
			}
			retry := send()
			var result Response
			if err := json.Unmarshal(retry.Body.Bytes(), &result); err != nil {
				t.Fatalf(
					"retry did not return a Console error: status=%d err=%v executions=%d",
					retry.Code,
					err,
					calls,
				)
			}
			if retry.Code != http.StatusOK || result.Error == nil ||
				result.Error.Code != "IdempotentResponseNotReplayable" || result.Error.StatusCode != 731409 || calls != 1 {
				t.Fatalf(
					"unexpected retry: status=%d error=%+v executions=%d",
					retry.Code,
					result.Error,
					calls,
				)
			}
		})
	}
}

func TestConsoleProxyCapturesTargetAndAppCode(t *testing.T) {
	engine := gin.New()
	engine.POST("/example/api/*any", Reverse(&conf.HTTPServerConfig{Listen: ":0"}, 731, engine))
	engine.POST("/example/internal/v1/Create", func(c *core.Context) {
		if c.Request.RemoteAddr != "203.0.113.17:1234" ||
			c.Request.RequestURI != "/example/internal/v1/Create?tag=a" {
			t.Errorf("request metadata: remote=%s uri=%s", c.Request.RemoteAddr, c.Request.RequestURI)
		}
		c.String(http.StatusInternalServerError, "not json")
	})
	req := httptest.NewRequest(http.MethodPost, "/example/api/v1/Create?tag=a", strings.NewReader("{}"))
	req.RemoteAddr = "203.0.113.17:1234"
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	if req.URL.Path != "/example/api/v1/Create" {
		t.Fatalf("original request path was changed: %s", req.URL.Path)
	}
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"statusCode":731500`) {
		t.Fatalf("missing explicit app code: status=%d body=%s", recorder.Code, recorder.Body)
	}
}

func TestParseRequestRewritesAPISegment(t *testing.T) {
	for _, test := range []struct{ path, want string }{
		{path: "/example/api", want: "/example/internal"},
		{path: "/example/api/v1/Create", want: "/example/internal/v1/Create"},
		{path: "/example/apiv2/api/v1/Create", want: "/example/apiv2/internal/v1/Create"},
		{path: "/api/api/v1/Create", want: "/api/internal/v1/Create"},
		{path: "/example/apiv2/v1/Create", want: ""},
		{path: "/example/api-docs/v1/Create", want: ""},
		{path: "/api/v1/Create", want: ""},
	} {
		t.Run(test.path, func(t *testing.T) {
			path, err := parseRequest(httptest.NewRequest(http.MethodGet, test.path, nil))
			if path != test.want || (test.want == "" && err != serrors.ErrorInvalidURI) ||
				(test.want != "" && err != nil) {
				t.Fatalf("parseRequest = %q, %v", path, err)
			}
		})
	}
}

func TestConsoleProxyWrapsUpstreamResponses(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		gzip   bool
		code   string
	}{
		{name: "empty 404", status: http.StatusNotFound, code: "Not Found"},
		{name: "empty 500", status: http.StatusInternalServerError, code: "Internal Server Error"},
		{name: "JSON error", status: http.StatusConflict, body: `{"code":"Conflict"}`, code: "Conflict"},
		{name: "gzip JSON", status: http.StatusOK, body: `{"ok":true}`, gzip: true, code: "Success"},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := gin.New()
			engine.GET("/example/api/*any", Reverse(nil, 731, engine))
			engine.GET("/example/internal/resource", func(c *core.Context) {
				w, r := c.Writer, c.Request
				if r.Header.Get("Accept-Encoding") != "" || r.Header.Get("If-Modified-Since") != "" {
					t.Errorf("proxy forwarded compression or conditional request headers")
				}
				w.Header().Set(constants.HeaderRequestID, "upstream-request")
				w.Header().Set("Content-Type", "application/json")
				if test.gzip {
					w.Header().Set("Content-Encoding", "GZIP")
					w.Header().Set("Transfer-Encoding", "chunked")
				}
				w.WriteHeader(test.status)
				if test.gzip {
					compressed := gzip.NewWriter(w)
					_, err := io.WriteString(compressed, test.body)
					if err != nil {
						t.Error(err)
					}
					if err := compressed.Close(); err != nil {
						t.Error(err)
					}
				} else if _, err := io.WriteString(w, test.body); err != nil {
					t.Error(err)
				}
			})
			req := httptest.NewRequest(http.MethodGet, "/example/api/resource", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			req.Header.Set("If-Modified-Since", time.Now().UTC().Format(http.TimeFormat))
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			if recorder.Code != http.StatusOK ||
				recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
				recorder.Header().Get("Content-Encoding") != "" ||
				recorder.Header().Get("Transfer-Encoding") != "" {
				t.Fatalf(
					"unexpected proxied response: %d %v %s",
					recorder.Code,
					recorder.Header(),
					recorder.Body,
				)
			}
			var response Response
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Error == nil || response.Error.Code != test.code ||
				response.Error.RequestID != "upstream-request" {
				t.Fatalf("unexpected response envelope: %s", recorder.Body)
			}
			if test.status >= 400 && response.Error.StatusCode != 731000+test.status {
				t.Fatalf("unexpected application status code: %d", response.Error.StatusCode)
			}
			if test.body == "" && response.Error.Message != test.code {
				t.Fatalf("unexpected error message: %q", response.Error.Message)
			}
			if test.gzip {
				data, ok := response.Data.(map[string]any)
				if !ok || data["ok"] != true {
					t.Fatalf("unexpected gzip response data: %#v", response.Data)
				}
			}
		})
	}
}

func TestRegisterConsoleAPIForwardsMethods(t *testing.T) {
	engine := gin.New()
	for _, name := range []string{"example", "other"} {
		engine.Any("/"+name+"/internal/*any", func(c *core.Context) {
			r := c.Request
			c.JSON(http.StatusOK, r.Method+" "+r.URL.RequestURI())
		})
	}
	names := []string{"other", "spare capacity"}
	RegisterConsoleAPI(engine, &conf.Config{
		AppName: "example",
		HTTPServer: conf.HTTPServerConfig{
			Listen: ":0", ConsoleProxyNames: names[:1],
		},
	})
	if names[1] != "spare capacity" {
		t.Fatalf("registering console routes modified the caller's slice: %v", names)
	}
	for _, name := range []string{"example", "other"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			recorder := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(
				t.Context(),
				method,
				"/"+name+"/api/resource%20name?tag=a",
				nil,
			)
			engine.ServeHTTP(recorder, req)
			want := method + " /" + name + "/internal/resource%20name?tag=a"
			var response Response
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatalf("%s: HTTP %d: %v", want, recorder.Code, err)
			}
			if recorder.Code != http.StatusOK || response.Data != want {
				t.Errorf("expected %q, got HTTP %d %s", want, recorder.Code, recorder.Body)
			}
		}
	}
}

func TestConsoleProxyStreamsBeforeHandlerReturns(t *testing.T) {
	for _, contentType := range []string{"text/event-stream; charset=utf-8", "application/octet-stream"} {
		t.Run(contentType, func(t *testing.T) {
			nextChunk := make(chan struct{})
			engine := gin.New()
			engine.GET("/example/api/*any", Reverse(nil, 731, engine))
			engine.GET("/example/internal/events", func(c *core.Context) {
				c.Header("Content-Type", contentType)
				c.Status(http.StatusAccepted)
				_, _ = c.Writer.WriteString("first\n")
				c.Writer.Flush()
				select {
				case <-nextChunk:
					_, _ = c.Writer.WriteString("second\n")
					c.Writer.Flush()
				case <-c.Request.Context().Done():
				}
			})
			frontend := httptest.NewUnstartedServer(engine)
			frontend.Config.WriteTimeout = 500 * time.Millisecond
			frontend.Start()
			defer frontend.Close()
			client := frontend.Client()
			client.Timeout = 5 * time.Second
			resp, err := client.Get(frontend.URL + "/example/api/events")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted || resp.Header.Get("Content-Type") != contentType {
				t.Fatalf("unexpected stream response: %d %v", resp.StatusCode, resp.Header)
			}
			reader := bufio.NewReader(resp.Body)
			if got, err := reader.ReadString(10); err != nil || got != "first\n" {
				t.Fatalf("first chunk = %q, %v", got, err)
			}
			if strings.HasPrefix(contentType, "text/event-stream") {
				time.Sleep(frontend.Config.WriteTimeout + 10*time.Millisecond)
			}
			close(nextChunk)
			if got, err := reader.ReadString(10); err != nil || got != "second\n" {
				t.Fatalf("second chunk = %q, %v", got, err)
			}
		})
	}
}

func TestConsoleProxyReroutesWebSocket(t *testing.T) {
	engine := gin.New()
	engine.UseRawPath = true
	engine.GET("/example/internal/*any", func(c *core.Context) {
		if got := c.Request.URL; got.Path != "/example/internal/socket name/part" ||
			got.RawPath != "" || got.EscapedPath() != "/example/internal/socket%20name/part" {
			t.Errorf("unexpected rewritten URL: %#v", got)
		}
		c.Status(http.StatusNoContent)
	})
	engine.GET("/example/api/*any", Reverse(&conf.HTTPServerConfig{}, 731, engine), func(c *core.Context) {
		t.Error("continued running the original route after rerouting")
	})
	engine.GET("/missing/api/*any", Reverse(&conf.HTTPServerConfig{}, 731, nil))
	for path, status := range map[string]int{
		"/example/api/socket%20name%2Fpart": http.StatusNoContent,
		"/missing/api/socket":               http.StatusInternalServerError,
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Connection", "keep-alive, Upgrade")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, req)
		if recorder.Code != status {
			t.Errorf("%s: got HTTP %d, want %d", path, recorder.Code, status)
		}
	}
}

func TestConsoleProxyLogsExcludeCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy.log")
	log, err := logger.NewLogger(
		&logger.Config{Level: "debug", Outputs: []logger.Output{{Type: "file", Path: path}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	engine := gin.New()
	engine.GET("/example/api/*any", Reverse(nil, 731, engine))
	engine.GET("/example/internal/resource", func(c *core.Context) {
		c.Header("Content-Encoding", "gzip")
		c.String(http.StatusOK, "invalid gzip")
	})
	req := httptest.NewRequest(http.MethodGet, "/example/api/resource?token=secret-query", nil)
	req = req.WithContext(logger.WithContext(req.Context(), log))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Cookie", "key=secret-cookie")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("invalid gzip returned status %d", recorder.Code)
	}
	log.Close()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"ProxyModifiedRequest", "ProxyError", "GET", "/example/internal/resource"} {
		if !strings.Contains(string(contents), expected) {
			t.Errorf("proxy log missing %q", expected)
		}
	}
	for _, secret := range []string{"Authorization", "secret-token", "Cookie", "secret-cookie", "secret-query"} {
		if strings.Contains(string(contents), secret) {
			t.Errorf("proxy log contains credential data: %q", secret)
		}
	}
}

func TestConsoleRejectsOversizedResponses(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		name := "JSON"
		if compressed {
			name = "gzip expansion"
		}
		t.Run(name, func(t *testing.T) {
			engine := gin.New()
			engine.GET("/example/api/*any", Reverse(nil, 731, engine))
			engine.GET("/example/internal/resource", func(c *core.Context) {
				c.Header("Content-Type", "application/json")
				var writer io.Writer = c.Writer
				if compressed {
					c.Header("Content-Encoding", "gzip")
					gz := gzip.NewWriter(writer)
					defer gz.Close()
					writer = gz
				}
				_, _ = io.WriteString(writer, `"`)
				chunk := strings.Repeat("a", 32<<10)
				for range maxConsoleResponseBytes / len(chunk) {
					if _, err := io.WriteString(writer, chunk); err != nil {
						return
					}
				}
				_, _ = io.WriteString(writer, `"`)
			})
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/example/api/resource", nil))
			if recorder.Code != http.StatusBadGateway || recorder.Body.Len() != 0 {
				t.Fatalf("oversized %s: HTTP %d, %d bytes", name, recorder.Code, recorder.Body.Len())
			}
		})
	}
}

func TestConsoleDispatchPreservesTLS(t *testing.T) {
	for _, mutual := range []bool{false, true} {
		name := "TLS"
		if mutual {
			name = "mTLS"
		}
		t.Run(name, func(t *testing.T) {
			engine := gin.New()
			RegisterConsoleAPI(engine, &conf.Config{
				AppName: "example", HTTPServer: conf.HTTPServerConfig{Listen: ":0"},
			})
			engine.GET("/example/internal/resource", func(c *core.Context) {
				state := c.Request.TLS
				if state == nil || !state.HandshakeComplete {
					t.Error("inner route received no TLS connection state")
					c.Status(http.StatusInternalServerError)
					return
				}
				if mutual &&
					(len(state.VerifiedChains) == 0 || state.PeerCertificates[0].Subject.CommonName != "console-client") {
					t.Error("inner route received no verified client certificate")
				}
				c.JSON(http.StatusOK, "secure")
			})
			server := httptest.NewUnstartedServer(engine)
			var certificate tls.Certificate
			if mutual {
				var roots *x509.CertPool
				certificate, roots = makeConsoleClientCertificate(t)
				server.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}
			}
			server.StartTLS()
			defer server.Close()
			client := server.Client()
			client.Timeout = 3 * time.Second
			if mutual {
				client.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{
					certificate,
				}
			}
			assertConsoleData(t, client, server.URL+"/example/api/resource", "secure")
		})
	}
}

func makeConsoleClientCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "console-client"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, publicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: privateKey, Leaf: leaf}, roots
}

func TestConsoleReloadsUseOnlyClientConnection(t *testing.T) {
	var router atomic.Pointer[core.Engine]
	var connections atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.Load().ServeHTTP(w, r)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	manager, err := conf.NewManagerFromConfig(&conf.Config{
		AppName: "example", AppCode: 731, RunMode: conf.RunModeTest,
		HTTPServer: conf.HTTPServerConfig{Listen: server.Listener.Addr().String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close(t.Context())
	unsubscribe, err := manager.Bind(func(_, next *conf.Config, _ []string) (func(), error) {
		engine := gin.New()
		RegisterConsoleAPI(engine, next)
		engine.GET("/example/internal/resource", func(c *core.Context) {
			c.JSON(http.StatusOK, next.HTTPServer.ConsoleProxyNames)
		})
		return func() { router.Store(engine) }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	server.Start()
	defer server.Close()
	client := server.Client()
	client.Timeout = 3 * time.Second
	for revision := range 40 {
		next := manager.Snapshot()
		name := "revision-" + strconv.Itoa(revision)
		next.HTTPServer.ConsoleProxyNames = []string{name}
		if err := manager.Update(next); err != nil {
			t.Fatal(err)
		}
		assertConsoleData(t, client, server.URL+"/example/api/resource", []any{name})
	}
	if got := connections.Load(); got != 1 {
		t.Fatalf("%d connections after reloads, want one client connection", got)
	}
}

func assertConsoleData(t *testing.T, client *http.Client, url string, want any) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var response Response
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("decode status %d response %q: %v", resp.StatusCode, body, err)
	}
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(response.Data, want) {
		t.Fatalf("got HTTP %d %s, want data %v", resp.StatusCode, body, want)
	}
}
