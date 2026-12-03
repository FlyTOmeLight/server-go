package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// DriverOpener constructs a GORM database handle for a registered driver name.
type DriverOpener func(config *Config) (*DB, error)

// ErrorMapper translates driver-specific database errors into framework errors.
// It returns (nil, false) when the error does not belong to that driver.
type ErrorMapper func(err error) (error, bool)

// TransactionAbortedChecker recognizes driver errors eligible for whole-transaction retry.
// Transaction also checks the stage and rollback outcome where required by the driver.
type TransactionAbortedChecker func(err error) bool

type namedErrorMapper struct {
	name   string
	mapper ErrorMapper
}

var (
	registryMu        sync.RWMutex
	drivers           = make(map[string]ContextDriverOpener)
	errorMappers      []namedErrorMapper
	abortedTxCheckers = make(map[string]TransactionAbortedChecker)
	driverErrorCodes  = make(map[string]func(error) (int, bool))
)

// RegisterDriver registers a GORM opener for the given Config.Driver constant.
func RegisterDriver(name string, opener DriverOpener) {
	if name == "" || opener == nil {
		return
	}
	RegisterContextDriver(name, func(ctx context.Context, config *Config) (*DB, error) {
		database, err := opener(config)
		if err != nil {
			return nil, err
		}
		connection, err := database.DB()
		if err != nil {
			return nil, err
		}
		if err := connection.PingContext(ctx); err != nil {
			return nil, errors.Join(err, connection.Close())
		}
		return database, nil
	})
}

// ContextDriverOpener constructs a GORM handle and verifies connectivity using ctx.
// The opener owns cleanup if initialization fails.
type ContextDriverOpener func(ctx context.Context, config *Config) (*DB, error)

// RegisterContextDriver registers an opener that manages its own connectivity check.
func RegisterContextDriver(name string, opener ContextDriverOpener) {
	if name == "" || opener == nil {
		return
	}
	registryMu.Lock()
	drivers[name] = opener
	registryMu.Unlock()
}

// RegisterErrorMapper registers a driver-specific error translator used by NewError.
func RegisterErrorMapper(name string, mapper ErrorMapper) {
	if name == "" || mapper == nil {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	for i := range errorMappers {
		if errorMappers[i].name == name {
			errorMappers[i].mapper = mapper
			return
		}
	}
	errorMappers = append(errorMappers, namedErrorMapper{name: name, mapper: mapper})
}

// RegisterTransactionAbortedChecker registers an abort classifier for a GORM dialector name.
func RegisterTransactionAbortedChecker(dialectorName string, checker TransactionAbortedChecker) {
	if dialectorName == "" || checker == nil {
		return
	}
	registryMu.Lock()
	abortedTxCheckers[dialectorName] = checker
	registryMu.Unlock()
}

func lookupDriver(name string) (ContextDriverOpener, bool) {
	registryMu.RLock()
	opener, ok := drivers[name]
	registryMu.RUnlock()
	return opener, ok
}

func mapDriverError(err error) (error, bool) {
	registryMu.RLock()
	mappers := make([]namedErrorMapper, len(errorMappers))
	copy(mappers, errorMappers)
	registryMu.RUnlock()
	for _, entry := range mappers {
		if mapped, ok := entry.mapper(err); ok {
			return mapped, true
		}
	}
	return nil, false
}

func lookupTransactionAbortedChecker(dialectorName string) (TransactionAbortedChecker, bool) {
	registryMu.RLock()
	checker, ok := abortedTxCheckers[dialectorName]
	registryMu.RUnlock()
	return checker, ok
}

func driverImportHint(name string) (string, bool) {
	switch name {
	case DriverPostgreSQL, DriverKingbase:
		return "postgres", true
	case DriverMySQL:
		return "mysql", true
	case DriverSQLite:
		return "sqlite", true
	case DriverClickHouse:
		return "clickhouse", true
	case DriverGaussDB:
		return "gaussdb", true
	default:
		return "", false
	}
}

func unregisteredDriverError(name string) error {
	if pkg, ok := driverImportHint(name); ok {
		return fmt.Errorf(
			"database driver %s is not registered; import _ \"github.com/FlyTOmeLight/server-go/db/%s\"",
			name,
			pkg,
		)
	}
	return fmt.Errorf("unsupported database driver: %s", name)
}

// RegisterDriverErrorCode registers a numeric error code extractor for SQL logs.
func RegisterDriverErrorCode(dialectorName string, extract func(error) (int, bool)) {
	if dialectorName == "" || extract == nil {
		return
	}
	registryMu.Lock()
	driverErrorCodes[dialectorName] = extract
	registryMu.Unlock()
}

func lookupDriverErrorCode(dialectorName string) func(error) (int, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return driverErrorCodes[dialectorName]
}
