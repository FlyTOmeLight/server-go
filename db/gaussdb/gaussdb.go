// Package gaussdb registers the GaussDB GORM driver with server-go/db.
package gaussdb

import (
	"gorm.io/driver/gaussdb"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterDriver(db.DriverGaussDB, newGaussDB)
	db.RegisterErrorMapper("gaussdb", db.MapSQLStateError)
}

func gaussdbDSN(config *db.Config) string {
	settings := *config
	if settings.TimeZone == "" {
		settings.TimeZone = "Asia/Shanghai"
	}
	dsn := db.LibpqDSN(&settings)
	if config.DSNParams != "" {
		return dsn + " " + config.DSNParams
	}
	return dsn + " application_name=server-go client_encoding=utf8"
}

func newGaussDB(config *db.Config) (*db.DB, error) {
	// GaussDB 为 PostgreSQL 兼容协议，直接使用 gaussdb 方言
	return gorm.Open(db.NewAIBaseDialectorWithIntegerBoolean("gaussdb", gaussdb.New(gaussdb.Config{
		DSN:                  gaussdbDSN(config),
		PreferSimpleProtocol: true, // disables implicit prepared statement usage
	})), db.NewGORMConfig(true))
}
