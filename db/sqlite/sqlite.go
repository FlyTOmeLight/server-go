// Package sqlite registers the SQLite GORM driver and error mapper with server-go/db.
package sqlite

import (
	"strings"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	serrors "github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterDriver(db.DriverSQLite, newSQLite)
	db.RegisterErrorMapper("sqlite", mapError)
}

func newSQLite(config *db.Config) (*db.DB, error) {
	return gorm.Open(sqlite.Open(config.DB), db.NewGORMConfig(true))
}

func mapError(err error) (error, bool) {
	if strings.HasPrefix(err.Error(), "UNIQUE constraint failed") {
		return serrors.ErrorResourceIsExists, true
	}
	return nil, false
}
