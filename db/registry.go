package db

import (
	"fmt"
	"sync"
)

// DriverOpener constructs a GORM database handle for a registered driver name.
type DriverOpener func(config *Config) (*DB, error)

// ErrorMapper translates driver-specific database errors into framework errors.
// It returns (nil, false) when the error does not belong to that driver.
type ErrorMapper func(err error) (error, bool)

// TransactionAbortedChecker reports whether err indicates the database already
// aborted and rolled back the whole transaction so a retry is safe.
type TransactionAbortedChecker func(err error) bool

type namedErrorMapper struct {
	name   string
	mapper ErrorMapper
}

var (
	registryMu        sync.RWMutex
	drivers           = make(map[string]DriverOpener)
	errorMappers      []namedErrorMapper
	abortedTxCheckers = make(map[string]TransactionAbortedChecker)
)

// RegisterDriver registers a GORM opener for the given Config.Driver constant.
func RegisterDriver(name string, opener DriverOpener) {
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

func lookupDriver(name string) (DriverOpener, bool) {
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
