// Package openapi registers the embedded Swagger/OpenAPI specification.
package openapi

import (
	"embed"
	"io/fs"

	"github.com/FlyTOmeLight/server-go/swagger"
)

//go:embed *_swagger.json
var swaggerSpecFS embed.FS

func init() {
	matches, err := fs.Glob(swaggerSpecFS, "*_swagger.json")
	if err != nil || len(matches) != 1 {
		return
	}
	data, err := fs.ReadFile(swaggerSpecFS, matches[0])
	if err != nil {
		return
	}
	swagger.Register("HelloWorld", data)
}
