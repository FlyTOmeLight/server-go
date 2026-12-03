// Package sqlite registers the SQLite GORM driver with server-go/db.
package sqlite

import (
	"net/url"
	"strings"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterDriver(db.DriverSQLite, newSQLite)
}

func newSQLite(config *db.Config) (*db.DB, error) {
	dsn, memory, err := sqliteDSN(config.DB)
	if err != nil {
		return nil, err
	}
	database, err := gorm.Open(sqlite.Open(dsn), db.NewDriverGORMConfig("sqlite", true))
	if err != nil {
		return nil, err
	}
	if memory && config.MaxOpenConns == 0 {
		pool, err := database.DB()
		if err != nil {
			return nil, err
		}
		pool.SetMaxOpenConns(1)
	}
	return database, nil
}

func sqliteDSN(dsn string) (string, bool, error) {
	path, query, _ := strings.Cut(dsn, "?")
	params, err := url.ParseQuery(query)
	if err != nil {
		return "", false, err
	}
	if path == ":memory:" || path == "file::memory:" || params.Get("mode") == "memory" {
		return dsn, true, nil
	}
	// Read-only and immutable files may be opened without changing the journal mode.
	if params.Get("mode") != "ro" && params.Get("immutable") != "1" {
		if !params.Has("_journal_mode") && !params.Has("_journal") {
			params.Set("_journal_mode", "WAL")
		}
		if !params.Has("_txlock") {
			params.Set("_txlock", "immediate")
		}
	}
	if !params.Has("_busy_timeout") && !params.Has("_timeout") {
		params.Set("_busy_timeout", "5000")
	}
	return path + "?" + params.Encode(), false, nil
}
