package console

import (
	"net/http"
	"slices"
	"strings"

	"github.com/FlyTOmeLight/server-go/conf"
	serrors "github.com/FlyTOmeLight/server-go/errors"
	"github.com/FlyTOmeLight/server-go/logger"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

func RegisterConsoleAPI(engine *core.Engine, config *conf.Config) {
	names := slices.Clone(config.HTTPServer.ConsoleProxyNames)
	if !slices.Contains(names, config.AppName) {
		names = append(names, config.AppName)
	}

	handler := Reverse(&config.HTTPServer, config.AppCode, engine)
	for _, name := range names {
		if name == "" {
			continue
		}
		path := "/" + name + "/api/*any"
		engine.GET(path, handler)
		engine.POST(path, handler)
		engine.PUT(path, handler)
		engine.PATCH(path, handler)
		engine.DELETE(path, handler)
	}
}

// Reverse adapts a Console route to its OpenAPI route on the same engine.
// The HTTP configuration parameter is retained for existing callers.
func Reverse(_ *conf.HTTPServerConfig, appCode int, engine *core.Engine) core.HandlerFunc {
	return func(c *core.Context) {
		c.Abort()
		path, err := parseRequest(c.Request)
		if err != nil {
			_ = c.Error(err)
			return
		}
		if engine == nil {
			c.Status(http.StatusInternalServerError)
			return
		}

		req := c.Request.Clone(c.Request.Context())
		req.URL.Path = path
		req.URL.RawPath = ""
		req.RequestURI = req.URL.RequestURI()
		log := logger.FromContext(req.Context())
		log.Debugf(req.Context(), "ProxyModifiedRequest method: %s, path: %s", req.Method, path)

		if isWebSocketUpgrade(req) {
			engine.ServeHTTP(c.Writer, req)
			return
		}

		req.Header.Del("If-Modified-Since")
		req.Header.Del("Accept-Encoding")
		capture := captureWriter{target: c.Writer, header: make(http.Header)}
		engine.ServeHTTP(&capture, req)
		if capture.streaming {
			return
		}
		if err := capture.respond(appCode); err != nil {
			log.Errorf(req.Context(), "ProxyError method: %s, path: %s, err: %v", req.Method, path, err)
			c.Status(http.StatusBadGateway)
		}
	}
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func parseRequest(r *http.Request) (string, error) {
	path := r.URL.Path
	prefix, remaining, found := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if prefix != "" && found {
		offset := len(path) - len(remaining)
		for segment := range strings.SplitSeq(remaining, "/") {
			if segment == "api" {
				return path[:offset] + "internal" + path[offset+len(segment):], nil
			}
			offset += len(segment) + 1
		}
	}
	return "", serrors.ErrorInvalidURI
}
