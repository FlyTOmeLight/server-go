package clickhouse

import (
	"net/url"
	"testing"

	"github.com/FlyTOmeLight/server-go/db"
)

func TestClickHouseDSN(t *testing.T) {
	config := &db.Config{
		Host: "localhost", Port: 9000, User: "test user+%",
		Password: `p%@/'\ ass&secure=true#`, DB: "db/name?&database=other",
	}
	parsed, err := url.Parse(clickhouseDSN(config))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "tcp" || parsed.Host != "localhost:9000" || parsed.Fragment != "" {
		t.Fatalf("unexpected ClickHouse URL: %q", parsed)
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		t.Fatal(err)
	}
	if len(query) != 3 || query.Get("database") != config.DB || query.Get("username") != config.User ||
		query.Get("password") != config.Password {
		t.Fatalf("ClickHouse parameters did not round-trip: %v", query)
	}
}
