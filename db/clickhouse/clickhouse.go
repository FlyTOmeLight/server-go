// Package clickhouse registers the ClickHouse GORM driver with server-go/db.
package clickhouse

import (
	"fmt"
	"net/url"

	"gorm.io/driver/clickhouse"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterDriver(db.DriverClickHouse, newClickHouse)
}

func clickhouseDSN(config *db.Config) string {
	query := url.Values{
		"database": {config.DB},
		"username": {config.User},
		"password": {config.Password},
	}
	dsn := url.URL{
		Scheme:   "tcp",
		Host:     fmt.Sprintf("%s:%d", config.Host, config.Port),
		RawQuery: query.Encode(),
	}
	return dsn.String()
}

func newClickHouse(config *db.Config) (*db.DB, error) {
	return gorm.Open(clickhouse.Open(clickhouseDSN(config)), db.NewGORMConfig(false))
}
