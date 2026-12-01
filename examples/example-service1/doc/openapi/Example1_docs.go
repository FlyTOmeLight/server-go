// Package openapi registers the embedded Swagger/OpenAPI specification.
package openapi

import (
	_ "embed"

	"github.com/FlyTOmeLight/server-go/swagger"
)

//go:embed Example1_swagger.json
var swaggerJSON []byte

func init() {
	swagger.Register("Example1", swaggerJSON)
}
