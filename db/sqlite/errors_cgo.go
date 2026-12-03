//go:build cgo

package sqlite

import (
	"errors"

	"github.com/mattn/go-sqlite3"

	serrors "github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterErrorMapper("sqlite", mapError)
	db.RegisterTransactionAbortedChecker("sqlite", isBusy)
	db.RegisterDriverErrorCode("sqlite", func(err error) (int, bool) {
		if driverErr, ok := sqliteError(err); ok {
			return int(driverErr.ExtendedCode), true
		}
		return 0, false
	})
}

func sqliteError(err error) (sqlite3.Error, bool) {
	var driverErr sqlite3.Error
	if errors.As(err, &driverErr) {
		return driverErr, true
	}
	var driverErrPtr *sqlite3.Error
	if errors.As(err, &driverErrPtr) && driverErrPtr != nil {
		return *driverErrPtr, true
	}
	return sqlite3.Error{}, false
}

func mapError(err error) (error, bool) {
	if driverErr, ok := sqliteError(err); ok {
		switch driverErr.ExtendedCode {
		case sqlite3.ErrConstraintUnique, sqlite3.ErrConstraintPrimaryKey, sqlite3.ErrConstraintRowID:
			return serrors.ErrorResourceIsExists, true
		}
	}
	return nil, false
}

func isBusy(err error) bool {
	driverErr, ok := sqliteError(err)
	return ok && (driverErr.Code == sqlite3.ErrBusy || driverErr.Code == sqlite3.ErrLocked)
}
