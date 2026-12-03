package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/FlyTOmeLight/server-go/constants"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

func TestBearerTokensOwnsCredentials(t *testing.T) {
	tokens := map[string]string{
		"credential": "user", "longer-service-credential": "service", "": "invalid", "empty-user": "",
	}
	middleware := BearerTokens(tokens)
	tokens["credential"] = "changed"
	tokens["later"] = "other"
	delete(tokens, "longer-service-credential")
	engine := gin.New()
	engine.GET("/", middleware, func(c *core.Context) {
		requireRequestIdentity(t, c, Identity{UserID: UserID(c), AuthMode: "Bearer"})
		c.String(200, UserID(c))
	})
	for _, tc := range []struct {
		header, body string
		status       int
	}{
		{header: "Bearer credential", body: "user", status: 200},
		{header: "Bearer longer-service-credential", body: "service", status: 200},
		{header: "Bearer later", status: 401},
		{header: "Bearer wrong", status: 401},
		{header: "Bearer empty-user", status: 401},
		{header: "Bearer ", status: 401},
		{header: "", status: 401},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Authorization", tc.header)
		engine.ServeHTTP(w, req)
		if w.Code != tc.status || (tc.status == 200 && w.Body.String() != tc.body) {
			t.Errorf("header %q: status=%d body=%s", tc.header, w.Code, w.Body.String())
		}
	}
}

func TestBearerTokensIdentityBoundary(t *testing.T) {
	for _, test := range []struct {
		name          string
		authorization []string
		status        int
	}{
		{
			name:          "duplicate Authorization headers",
			authorization: []string{"Bearer credential", "Bearer credential"},
			status:        http.StatusUnauthorized,
		},
		{
			name:          "replaces stale identity",
			authorization: []string{"Bearer credential"},
			status:        http.StatusOK,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := gin.New()
			engine.Use(func(c *core.Context) {
				c.Set(constants.KeyTenantID, "previous tenant")
				c.Set(constants.KeyProjectID, "previous project")
				c.Set(constants.KeyUserID, "previous user")
				c.Set(constants.KeyUserName, "previous name")
				c.Set(constants.KeyUserRole, "previous role")
				c.Set(constants.KeyImpersonateOriginTenantID, "previous origin tenant")
				c.Set(constants.KeyImpersonateOriginUserID, "previous origin user")
				c.Set(constants.KeyImpersonateOriginProjectID, "previous origin project")
				c.Set(constants.KeyAuthMode, "Internal")
				SyncIdentityToRequestContext(c)
			})
			engine.Use(BearerTokens(map[string]string{"credential": "service"}))
			engine.GET("/", func(c *core.Context) {
				requireRequestIdentity(t, c, Identity{UserID: "service", AuthMode: "Bearer"})
				c.Status(http.StatusOK)
			})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			for _, value := range test.authorization {
				req.Header.Add("Authorization", value)
			}
			writer := httptest.NewRecorder()
			engine.ServeHTTP(writer, req)
			if writer.Code != test.status {
				t.Fatalf("status = %d, want %d", writer.Code, test.status)
			}
		})
	}
}

func TestParseBearerTokens(t *testing.T) {
	for _, raw := range []string{"", `{}`, `{"short":"user"}`, `{"123456789012345678901234":" "}`} {
		if _, err := ParseBearerTokens(raw); err == nil {
			t.Fatalf("invalid credentials accepted")
		}
	}
	tokens, err := ParseBearerTokens(`{"123456789012345678901234":"user"}`)
	if err != nil || tokens["123456789012345678901234"] != "user" {
		t.Fatalf("tokens=%v err=%v", tokens, err)
	}
}
