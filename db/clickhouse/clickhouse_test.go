package clickhouse

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	gormclickhouse "gorm.io/driver/clickhouse"

	"github.com/FlyTOmeLight/server-go/db"
)

func TestClickHouseDSN(t *testing.T) {
	config := &db.Config{
		Host: "localhost", User: "test user+%",
		Password: `p%@/'\ ass&secure=true#`, DB: "db/name?&database=other",
		DSNParams: "secure=true&dial_timeout=2s&max_execution_time=10&database=override",
	}
	dsn, err := clickhouseDSN(config)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(dsn)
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
	if len(query) != 6 || query.Get("database") != config.DB || query.Get("username") != config.User ||
		query.Get("password") != config.Password ||
		query.Get("secure") != "true" || query.Get("dial_timeout") != "2s" ||
		query.Get("max_execution_time") != "10" {
		t.Fatalf("ClickHouse parameters did not round-trip: %v", query)
	}
}

func TestNewClickHouseCancelsStartupHandshake(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := db.NewDB(ctx, &db.Config{
			Driver: db.DriverClickHouse, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
			User: "user", DB: "test", DSNParams: "dial_timeout=5s",
		})
		done <- err
	}()
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// The client has started the native handshake, and is waiting for the server hello.
	if _, err := socket.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("NewDB returned %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("NewDB remained blocked by the native handshake")
	}
}

func TestClickHouseUsesConnectionAfterStartupCancel(t *testing.T) {
	portValue := os.Getenv("SERVER_GO_TEST_CLICKHOUSE_PORT")
	if portValue == "" {
		t.Skip("SERVER_GO_TEST_CLICKHOUSE_PORT not set")
	}
	port, err := strconv.Atoi(portValue)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	database, err := db.NewDB(ctx, &db.Config{
		Driver: db.DriverClickHouse, Host: "127.0.0.1", Port: port,
		User: "servergo", Password: os.Getenv("SERVER_GO_TEST_CLICKHOUSE_PASSWORD"),
		DB: "default", DSNParams: "max_threads=2", MaxOpenConns: 1,
	})
	if err != nil {
		t.Fatal("database connection failed")
	}
	pool, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	cancel()
	var version string
	require.NoError(t, pool.QueryRowContext(t.Context(), "SELECT version()").Scan(&version))
	require.Equal(t, version, database.Dialector.(*gormclickhouse.Dialector).Version)
	var threads uint64
	if err := pool.QueryRowContext(t.Context(), "SELECT getSetting('max_threads')").Scan(&threads); err != nil {
		t.Fatal(err)
	}
	if threads != 2 {
		t.Fatalf("max_threads = %d; want 2", threads)
	}
}

func TestClickHouseVersionCapabilities(t *testing.T) {
	for _, tc := range []struct {
		version               string
		noRename, noPrecision bool
	}{
		{version: "20.3.9.76", noRename: true, noPrecision: true},
		{version: "20.4.1.1", noPrecision: true},
		{version: "21.10.6.2", noPrecision: true},
		{version: "21.11.1.1"},
		{version: "25.12.1.649"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			config := clickhouseVersionConfig(tc.version)
			require.True(t, config.SkipInitializeWithVersion)
			require.Equal(t, tc.noRename, config.DontSupportRenameColumn)
			require.Equal(t, tc.noPrecision, config.DontSupportColumnPrecision)
		})
	}
}

func TestClickHouseStartupVersionQueryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan string, 1)
	pool := sql.OpenDB(versionConnector{started: started})
	t.Cleanup(func() { _ = pool.Close() })
	done := make(chan error, 1)
	go func() {
		_, err := openClickHouse(ctx, pool, "")
		done <- err
	}()
	select {
	case query := <-started:
		require.Equal(t, "SELECT version()", query)
	case <-time.After(time.Second):
		t.Fatal("ClickHouse did not query the version")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("ClickHouse version query did not stop on cancellation")
	}
}

type versionConnector struct {
	driver.Connector
	started chan<- string
}

func (c versionConnector) Connect(context.Context) (driver.Conn, error) {
	return versionConn{started: c.started}, nil
}

type versionConn struct {
	driver.Conn
	started chan<- string
}

func (c versionConn) QueryContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.started <- query
	<-ctx.Done()
	return nil, ctx.Err()
}

func (versionConn) Close() error { return nil }
