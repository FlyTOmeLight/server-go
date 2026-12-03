// Package postgres registers the PostgreSQL and Kingbase GORM drivers with server-go/db.
package postgres

import (
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterDriver(db.DriverPostgreSQL, newPostgreSQL)
	db.RegisterDriver(db.DriverKingbase, newKingbase)
	db.RegisterErrorMapper("postgres", db.MapSQLStateError)
}

func postgresDSN(config *db.Config) string {
	if config.DSN != "" {
		return config.DSN
	}
	settings := *config
	if settings.TimeZone == "" {
		settings.TimeZone = "Asia/Shanghai"
	}
	dsn := db.LibpqDSN(&settings)
	if config.DSNParams != "" {
		dsn += " " + config.DSNParams
	}
	return dsn
}

func newPostgreSQL(config *db.Config) (*db.DB, error) {
	return gorm.Open(db.NewAIBaseDialector("postgres", postgres.New(postgres.Config{
		DSN:                  postgresDSN(config),
		PreferSimpleProtocol: true, // disables implicit prepared statement usage
	})), db.NewGORMConfig(false))
}

func kingbaseDSN(config *db.Config) string {
	dsn := db.LibpqDSN(config)
	if config.DSNParams != "" {
		return dsn + " " + config.DSNParams
	}
	if config.TimeZone == "" {
		dsn += " TimeZone=Asia/Shanghai"
	}
	return dsn + " application_name=server-go client_encoding=utf8"
}

func newKingbase(config *db.Config) (*db.DB, error) {
	pgDialector := postgres.New(postgres.Config{
		DSN:                  kingbaseDSN(config),
		PreferSimpleProtocol: true,
	})
	// Kingbase 使用 PostgreSQL 兼容模式，并统一按整数绑定布尔参数。
	baseDialector := db.NewAIBaseDialectorWithIntegerBoolean("postgres", pgDialector)
	return gorm.Open(baseDialector, db.NewGORMConfig(true))
}
