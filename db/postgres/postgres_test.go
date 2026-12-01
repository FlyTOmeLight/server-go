package postgres

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"

	"github.com/FlyTOmeLight/server-go/db"
)

func TestPostgreSQLDSN(t *testing.T) {
	for _, dsn := range []string{
		"postgres://user:p%40ss@localhost:5432/test?sslmode=verify-full&search_path=tenant&TimeZone=UTC",
		"host=localhost port=5432 user=user password='p ass' dbname=test sslmode=require search_path=tenant TimeZone=UTC",
	} {
		config := &db.Config{Driver: db.DriverPostgreSQL, DSN: dsn}
		database, err := newPostgreSQL(config)
		if err != nil {
			t.Fatal(err)
		}
		dialect := database.Dialector.(*db.AIBaseDialector).Dialector.(*postgres.Dialector)
		if dialect.DSN != dsn {
			t.Fatalf("DSN changed: %q", dialect.DSN)
		}
		if !dialect.PreferSimpleProtocol {
			t.Fatal("simple protocol disabled")
		}
		connection, err := database.DB()
		if err != nil {
			t.Fatal(err)
		}
		if err := connection.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLibpqDSNs(t *testing.T) {
	const params = "application_name='custom%2F value'"
	for _, tc := range []struct {
		name        string
		build       func(*db.Config) string
		defaultApp  string
		defaultTime bool
	}{
		{name: "PostgreSQL", build: postgresDSN, defaultTime: true},
		{name: "Kingbase", build: kingbaseDSN, defaultApp: "server-go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, custom := range []bool{false, true} {
				config := &db.Config{
					Host: `test host'\`, Port: 5432, User: `test user'\`, DB: `test db'\`,
					Password: `p%@/'\ ass' sslmode=require`,
				}
				wantApp := tc.defaultApp
				if custom {
					config.DSNParams = params
					wantApp = "custom%2F value"
				}
				dsn := tc.build(config)
				parsed, err := pgconn.ParseConfig(dsn)
				if err != nil {
					t.Fatal(err)
				}
				if parsed.Host != config.Host || parsed.Port != uint16(config.Port) ||
					parsed.User != config.User ||
					parsed.Password != config.Password ||
					parsed.Database != config.DB {
					t.Fatalf("libpq connection fields did not round-trip: %q", dsn)
				}
				if parsed.TLSConfig != nil || len(parsed.Fallbacks) != 0 {
					t.Fatalf("password changed sslmode: %q", dsn)
				}
				if (custom || wantApp != "") && parsed.RuntimeParams["application_name"] != wantApp {
					t.Fatalf(
						"application_name = %q, want %q",
						parsed.RuntimeParams["application_name"],
						wantApp,
					)
				}
				wantTimeZones := 0
				if !custom || tc.defaultTime {
					wantTimeZones = 1
				}
				if got := strings.Count(dsn, "TimeZone=Asia/Shanghai"); got != wantTimeZones {
					t.Fatalf("DSN has %d default time zones, want %d: %q", got, wantTimeZones, dsn)
				}
			}
		})
	}
}
