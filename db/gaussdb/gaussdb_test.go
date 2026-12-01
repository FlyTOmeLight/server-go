package gaussdb

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/FlyTOmeLight/server-go/db"
)

func TestGaussDBDSN(t *testing.T) {
	const params = "application_name='custom%2F value'"
	for _, custom := range []bool{false, true} {
		config := &db.Config{
			Host: `test host'\`, Port: 5432, User: `test user'\`, DB: `test db'\`,
			Password: `p%@/'\ ass' sslmode=require`,
		}
		wantApp := "server-go"
		if custom {
			config.DSNParams = params
			wantApp = "custom%2F value"
		}
		dsn := gaussdbDSN(config)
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
		if parsed.RuntimeParams["application_name"] != wantApp {
			t.Fatalf(
				"application_name = %q, want %q",
				parsed.RuntimeParams["application_name"],
				wantApp,
			)
		}
		if got := strings.Count(dsn, "TimeZone=Asia/Shanghai"); got != 1 {
			t.Fatalf("DSN has %d default time zones, want 1: %q", got, dsn)
		}
	}
}
