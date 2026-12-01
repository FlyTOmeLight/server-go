// Package swaggo bridges legacy generated swaggo/swag OpenAPI templates into
// server-go/swagger without pulling swaggo/swag into services using embed.
package swaggo

import (
	"github.com/swaggo/swag"

	"github.com/FlyTOmeLight/server-go/swagger"
)

func init() {
	swagger.SetFallbackReader(func(prefix string) (string, error) {
		return swag.ReadDoc(prefix)
	})
}
