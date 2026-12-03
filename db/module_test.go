package db_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
	_ "github.com/FlyTOmeLight/server-go/db/sqlite"
)

type closeErrorConnector struct {
	driver.Connector
	err error
}

func (c closeErrorConnector) Close() error { return c.err }

func TestModuleRetainsDBOnCloseError(t *testing.T) {
	closeErr := errors.New("driver close failed")
	pool := sql.OpenDB(closeErrorConnector{err: closeErr})
	t.Cleanup(func() { _ = pool.Close() })
	database := &db.DB{Config: &gorm.Config{ConnPool: pool}}
	module := &db.Module{DB: database}

	if err := module.Close(t.Context()); !errors.Is(err, closeErr) {
		t.Fatalf("Close returned %v, want %v", err, closeErr)
	}
	if module.DB != database {
		t.Fatal("failed close discarded the database")
	}
	// database/sql treats the second Close on the same pool as a no-op.
	if err := module.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if module.DB != nil {
		t.Fatal("successful retry retained the database")
	}
}

func TestModuleOwnsIndependentDatabases(t *testing.T) {
	ctx := context.Background()
	first := &db.Module{Config: &db.Config{Driver: db.DriverSQLite, DB: ":memory:"}}
	second := &db.Module{Config: &db.Config{Driver: db.DriverSQLite, DB: ":memory:"}}
	if err := first.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close(ctx); _ = second.Close(ctx) })
	if err := first.DB.Exec("CREATE TABLE example (id INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	if second.DB.Migrator().HasTable("example") {
		t.Fatal("database state leaked to another module")
	}
	connection, err := first.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := connection.PingContext(ctx); err == nil {
		t.Fatal("SQL connection remains open")
	}
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if first.DB != nil {
		t.Fatal("closed module exposes a database")
	}
}

func TestModuleRejectsMissingConfigAndCancelledInitialization(t *testing.T) {
	if err := (&db.Module{}).Initialize(context.Background()); err == nil {
		t.Fatal("missing configuration accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	module := &db.Module{Config: &db.Config{Driver: db.DriverSQLite, DB: ":memory:"}}
	if err := module.Initialize(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled initialization: %v", err)
	}
	if module.DB != nil {
		t.Fatal("failed initialization published a database")
	}
	if err := module.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestModuleConcurrentLifecycle(t *testing.T) {
	module := &db.Module{Config: &db.Config{Driver: db.DriverSQLite, DB: ":memory:"}}
	var group sync.WaitGroup
	var opened atomic.Int32
	for range 8 {
		group.Go(func() {
			if err := module.Initialize(t.Context()); err == nil {
				opened.Add(1)
			}
		})
	}
	group.Wait()
	if opened.Load() != 1 {
		t.Fatalf("successful initializations = %d; want 1", opened.Load())
	}
	for range 8 {
		group.Go(func() {
			if err := module.Close(t.Context()); err != nil {
				t.Errorf("concurrent Close: %v", err)
			}
		})
	}
	group.Wait()
	if module.DB != nil {
		t.Fatal("concurrent Close retained database")
	}
}
