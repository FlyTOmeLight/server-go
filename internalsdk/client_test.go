package internalsdk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlyTOmeLight/server-go/constants"
	core "github.com/FlyTOmeLight/server-go/pkg"
	"github.com/FlyTOmeLight/server-go/sdk"
)

func TestWrapPropagatesContextAndKeepsRequestsIsolated(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("request lost API key authentication: %v", r.Header)
		}
		if user := r.Header.Get(constants.HeaderImpersonateUserID); user != r.URL.Query().Get("user") {
			t.Errorf("identity mixed between requests: %v", r.Header)
		}
		if project := r.Header.Get(
			constants.HeaderImpersonateProjectID,
		); project != "project-"+r.URL.Query().
			Get("user") {
			t.Errorf("project identity mixed between requests: %v", r.Header)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewInternalClientWithConfig(&InternalClientConfig{
		Config: &sdk.Config{
			Endpoint:    server.URL,
			Credentials: &sdk.Credentials{AuthType: sdk.AuthTypeAPIKey, APIKey: "token"},
		},
		EnableImpersonate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	inbound, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ctx := &core.Context{Request: httptest.NewRequest(http.MethodGet, "/", nil).WithContext(inbound)}
	request := Wrap(client, ctx)
	if request.Context() != inbound {
		t.Fatal("wrapped request does not use inbound context")
	}
	cancel()
	if _, err := request.Get("/"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("canceled request reached downstream server")
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			user := fmt.Sprint(i)
			ctx := &core.Context{Request: httptest.NewRequest(http.MethodGet, "/", nil)}
			ctx.Set(constants.KeyUserID, user)
			ctx.Set(constants.KeyTenantID, "tenant")
			ctx.Set(constants.KeyProjectID, "project-"+user)
			if _, err := client.R(ctx).SetQueryParam("user", user).Get("/"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if requests.Load() != 20 {
		t.Fatalf("expected 20 requests, got %d", requests.Load())
	}
	if client.R(nil).Header.Get(constants.HeaderImpersonateUserID) != "" {
		t.Fatal("request identity leaked into shared client headers")
	}
}

func TestNewInternalClientRequiresConfig(t *testing.T) {
	for _, test := range []struct {
		name   string
		config *InternalClientConfig
	}{
		{name: "nil"},
		{name: "missing base config", config: &InternalClientConfig{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, err := NewInternalClientWithConfig(test.config)
			if err == nil || client != nil {
				t.Fatalf("got client=%v err=%v", client, err)
			}
		})
	}
}

func TestInternalRequestHandlesMissingContextAndEmptyHeaders(t *testing.T) {
	client, err := NewInternalClientWithConfig(&InternalClientConfig{
		Config: &sdk.Config{Endpoint: "http://localhost"}, EnableImpersonate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	withHeader := &core.Context{Request: httptest.NewRequest(http.MethodGet, "/", nil)}
	withHeader.Request.Header.Set(constants.HeaderRequestID, "header-id")
	withIdentity := &core.Context{}
	withIdentity.Set(constants.KeyRequestID, "gin-id")
	withIdentity.Set(constants.KeyTenantID, "tenant")
	withIdentity.Set(constants.KeyUserID, "user")

	for _, test := range []struct {
		name, requestID, tenant, user string
		ctx                           *core.Context
	}{
		{name: "nil context"},
		{name: "missing HTTP request", ctx: &core.Context{}},
		{name: "request ID header fallback", ctx: withHeader, requestID: "header-id"},
		{name: "partial Gin identity", ctx: withIdentity, requestID: "gin-id", tenant: "tenant", user: "user"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := client.R(test.ctx)
			for header, want := range map[string]string{
				constants.HeaderRequestID:            test.requestID,
				constants.HeaderImpersonateTenantID:  test.tenant,
				constants.HeaderImpersonateUserID:    test.user,
				constants.HeaderImpersonateProjectID: "",
			} {
				values := request.Header.Values(header)
				if (want == "" && len(values) != 0) ||
					(want != "" && (len(values) != 1 || values[0] != want)) {
					t.Errorf("%s = %q, want %q", header, values, want)
				}
			}
		})
	}
}
