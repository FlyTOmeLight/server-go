package metrics

import (
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/FlyTOmeLight/server-go/internal/httpdiag"
	core "github.com/FlyTOmeLight/server-go/pkg"
)

func init() {
	httpdiag.RegisterMetrics(Metrics)
}

func Metrics() core.HandlerFunc {
	return gin.WrapH(promhttp.Handler())
}
