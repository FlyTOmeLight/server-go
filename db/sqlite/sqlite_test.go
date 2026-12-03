package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

func TestNewDBRetainsDefaultIdleConnections(t *testing.T) {
	database, err := db.NewDB(t.Context(), &db.Config{Driver: db.DriverSQLite, DB: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	if err := connection.PingContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if idle := connection.Stats().Idle; idle == 0 {
		t.Fatal("default pool discarded its idle connection after ping")
	}
}

func TestSQLiteMemoryPoolLimit(t *testing.T) {
	for _, test := range []struct {
		dsn         string
		limit, want int
	}{
		{dsn: ":memory:", want: 1},
		{dsn: "file::memory:?cache=shared", want: 1},
		{dsn: "file:w3?mode=memory&cache=shared", want: 1},
		{dsn: "file:w3-explicit?mode=memory&cache=shared", limit: 3, want: 3},
	} {
		t.Run(test.dsn, func(t *testing.T) {
			dsn, memory, err := sqliteDSN(test.dsn)
			require.NoError(t, err)
			require.True(t, memory)
			require.Equal(t, test.dsn, dsn)
			database := openTestDB(t, test.dsn, test.limit)
			pool, err := database.DB()
			require.NoError(t, err)
			require.Equal(t, test.want, pool.Stats().MaxOpenConnections)
		})
	}
}

func TestSQLiteConcurrentReadTransactions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "readers.db")
	dsn, memory, err := sqliteDSN(path + "?cache=private")
	require.NoError(t, err)
	require.False(t, memory)
	require.Equal(t, path+"?_busy_timeout=5000&_journal_mode=WAL&cache=private", dsn)
	database := openTestDB(t, path, 2)
	require.NoError(t, database.Exec("CREATE TABLE readers (value INTEGER)").Error)
	require.NoError(t, database.Exec("INSERT INTO readers VALUES (42)").Error)
	pool, err := database.DB()
	require.NoError(t, err)
	tx, err := pool.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	require.NoError(t, err)
	defer tx.Rollback()
	var value int
	require.NoError(t, tx.QueryRowContext(t.Context(), "SELECT value FROM readers").Scan(&value))
	require.Equal(t, 42, value)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		second, err := pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			done <- err
			return
		}
		var value int
		err = second.QueryRowContext(ctx, "SELECT value FROM readers").Scan(&value)
		if err == nil && value != 42 {
			err = fmt.Errorf("second read returned %d, want 42", value)
		}
		done <- errors.Join(err, second.Rollback())
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("second read-only transaction was blocked by the first")
	}
}

func TestSQLiteFileDefaultsAndExplicitOptions(t *testing.T) {
	for _, test := range []struct {
		name, params, journal string
		timeout               int
	}{
		{name: "defaults", journal: "wal", timeout: 5000},
		{name: "explicit overrides and aliases", params: "?_journal=DELETE&_timeout=3&_txlock=deferred", journal: "delete", timeout: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			database := openTestDB(t, filepath.Join(t.TempDir(), "test.db")+test.params, 0)
			pool, err := database.DB()
			require.NoError(t, err)
			require.Equal(t, 0, pool.Stats().MaxOpenConnections)
			var journal string
			require.NoError(t, pool.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&journal))
			require.Equal(t, test.journal, journal)
			var timeout int
			require.NoError(t, pool.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&timeout))
			require.Equal(t, test.timeout, timeout)

			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			tx, err := pool.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer tx.Rollback()
			require.NoError(t, pool.PingContext(ctx))
		})
	}
}

func TestSQLiteWrappedConstraintErrors(t *testing.T) {
	database := openTestDB(t, ":memory:", 0)
	require.NoError(
		t,
		database.Exec("CREATE TABLE constraint_probe (id INTEGER PRIMARY KEY, label TEXT UNIQUE)").Error,
	)
	require.NoError(t, database.Exec("INSERT INTO constraint_probe VALUES (1, 'first')").Error)
	for _, statement := range []string{
		"INSERT INTO constraint_probe VALUES (1, 'second')",
		"INSERT INTO constraint_probe VALUES (2, 'first')",
	} {
		err := database.Exec(statement).Error
		require.Error(t, err)
		require.ErrorIs(t, db.NewError(fmt.Errorf("wrapped: %w", err)), apierr.ErrorResourceIsExists)
	}
}

func TestSQLiteBusyCallbackRetriesAfterRollback(t *testing.T) {
	database := openTestDB(t, filepath.Join(t.TempDir(), "test.db")+"?_busy_timeout=1&_txlock=deferred", 0)
	require.NoError(t, database.Exec("CREATE TABLE retry_probe (id INTEGER)").Error)
	pool, err := database.DB()
	require.NoError(t, err)
	writer, err := pool.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer writer.Rollback()
	_, err = writer.ExecContext(t.Context(), "INSERT INTO retry_probe VALUES (1)")
	require.NoError(t, err)
	attempts := 0
	err = db.Transaction(t.Context(), database, db.TransactionOptions{
		Retry: &db.TransactionRetry{MaxAttempts: 2, Timeout: time.Second},
	}, func(tx *db.DB) error {
		attempts++
		err := tx.Exec("INSERT INTO retry_probe VALUES (2)").Error
		if attempts == 1 {
			if err == nil {
				return errors.New("expected writer to hold the lock")
			}
			if rollbackErr := writer.Rollback(); rollbackErr != nil {
				return rollbackErr
			}
		}
		return err
	})
	require.NoError(t, err)
	require.Equal(t, 2, attempts)
}

func openTestDB(t *testing.T, dsn string, limit int) *db.DB {
	t.Helper()
	database, err := db.NewDB(t.Context(), &db.Config{Driver: db.DriverSQLite, DB: dsn, MaxOpenConns: limit})
	require.NoError(t, err)
	pool, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	return database
}
