package postgres

import (
	"os"
	"testing"
	"time"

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
				wantZone := ""
				if !custom || tc.defaultTime {
					wantZone = "Asia/Shanghai"
				}
				if got := parsed.RuntimeParams["TimeZone"]; got != wantZone {
					t.Fatalf("TimeZone = %q, want %q", got, wantZone)
				}
			}
		})
	}
}

func TestPostgreSQLTLSAndTimeZone(t *testing.T) {
	config := &db.Config{Host: "localhost", User: "tester", DB: "test", SSLMode: "require", TimeZone: "UTC"}
	parsed, err := pgconn.ParseConfig(postgresDSN(config))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Port != 5432 || parsed.TLSConfig == nil || parsed.RuntimeParams["TimeZone"] != "UTC" {
		t.Fatalf(
			"port=%d, TLS=%t, TimeZone=%q",
			parsed.Port,
			parsed.TLSConfig != nil,
			parsed.RuntimeParams["TimeZone"],
		)
	}
}

func TestPostgreSQLSessionTimeZone(t *testing.T) {
	dsn := os.Getenv("SERVER_GO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("SERVER_GO_TEST_POSTGRES_DSN not set")
	}
	server, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ zone, want string }{
		{want: "Asia/Shanghai"},
		{zone: "UTC", want: "UTC"},
	} {
		t.Run(test.want, func(t *testing.T) {
			database, err := db.NewDB(t.Context(), &db.Config{
				Driver: db.DriverPostgreSQL, Host: server.Host, Port: int(server.Port),
				User: server.User, Password: server.Password, DB: server.Database, TimeZone: test.zone,
			})
			if err != nil {
				t.Fatal("database connection failed")
			}
			pool, err := database.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			var zone string
			var timestamp time.Time
			if err := pool.QueryRowContext(t.Context(), `SELECT current_setting('timezone'),
				TIMESTAMP '2025-01-09 15:02:42'`).Scan(&zone, &timestamp); err != nil {
				t.Fatal(err)
			}
			if zone != test.want || timestamp.Location().String() != test.want || timestamp.Hour() != 15 {
				t.Fatalf("unexpected session time zone or timestamp: %q, %v", zone, timestamp)
			}
		})
	}
}
