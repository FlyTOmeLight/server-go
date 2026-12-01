package sqlite

import (
	"testing"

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
