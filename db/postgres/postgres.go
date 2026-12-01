// Package postgres registers the PostgreSQL and Kingbase GORM drivers with server-go/db.
package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	serrors "github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterDriver(db.DriverPostgreSQL, newPostgreSQL)
	db.RegisterDriver(db.DriverKingbase, newKingbase)
	db.RegisterErrorMapper("postgres", mapError)
}

func postgresDSN(config *db.Config) string {
	if config.DSN != "" {
		return config.DSN
	}
	dsn := db.LibpqDSN(config) + " TimeZone=Asia/Shanghai"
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
	return dsn + " TimeZone=Asia/Shanghai application_name=server-go client_encoding=utf8"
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

func mapError(err error) (error, bool) {
	var postgresErr *pgconn.PgError
	if !errors.As(err, &postgresErr) {
		return nil, false
	}
	switch postgresErr.Code {
	case "23505": // unique_violation
		return serrors.ErrorResourceIsExists, true
	case "22P02": // invalid_text_representation
		return serrors.NewInvalidParameter("invalid input syntax"), true
	default:
		return nil, false
	}
}
