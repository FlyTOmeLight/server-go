// Package all registers all optional HTTP diagnostic integrations
// (metrics and swagger) for use with server-go/httpintegration.
package all

import (
	_ "github.com/FlyTOmeLight/server-go/metrics"
	_ "github.com/FlyTOmeLight/server-go/swagger"
)
