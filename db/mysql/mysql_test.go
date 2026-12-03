package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func TestMySQLDSN(t *testing.T) {
	for _, tc := range []struct {
		name              string
		params            string
		timeZone          string
		charset           string
		location          string
		dial, read, write time.Duration
	}{
		{
			name: "defaults", charset: "utf8mb4", location: time.Local.String(),
			dial: 5 * time.Second, read: 30 * time.Second, write: 30 * time.Second,
		},
		{
			name: "configured zone", charset: "utf8mb4", location: "Asia/Shanghai", timeZone: "Asia/Shanghai",
			dial: 5 * time.Second, read: 30 * time.Second, write: 30 * time.Second,
		},
		{
			name: "custom params take priority", charset: "utf8", location: "Asia/Shanghai", timeZone: "UTC",
			params: "charset=utf8&custom=sample%2Fvalue%25&loc=Asia%2FShanghai&timeout=100ms&readTimeout=0s&writeTimeout=2s",
			dial:   100 * time.Millisecond, write: 2 * time.Second,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := &db.Config{
				Host: "localhost", Port: 0, User: "test",
				Password: `p%@/'\ ass`, DB: "db/name?% @", DSNParams: tc.params, TimeZone: tc.timeZone,
			}
			dsn := mysqlDSN(config)
			parsed, err := mysqldriver.ParseDSN(dsn)
			if err != nil {
				t.Fatal(err)
			}
			if parsed.User != config.User || parsed.Passwd != config.Password ||
				parsed.DBName != config.DB ||
				parsed.Net != "tcp" ||
				parsed.Addr != "localhost:3306" {
				t.Fatalf("MySQL connection fields did not round-trip: %q", dsn)
			}
			if !parsed.ParseTime || !parsed.InterpolateParams || parsed.Loc.String() != tc.location ||
				!parsed.AllowNativePasswords || !parsed.CheckConnLiveness ||
				parsed.Timeout != tc.dial || parsed.ReadTimeout != tc.read || parsed.WriteTimeout != tc.write {
				t.Fatalf("unexpected MySQL driver defaults: %q", dsn)
			}
			_, query, ok := strings.Cut(dsn, "?")
			if !ok {
				t.Fatal("DSN has no query")
			}
			values, err := url.ParseQuery(query)
			if err != nil {
				t.Fatal(err)
			}
			if charsets := values["charset"]; len(charsets) != 1 || charsets[0] != tc.charset {
				t.Fatalf("charset = %v, want [%s]", charsets, tc.charset)
			}
			if len(values["loc"]) != 1 {
				t.Fatalf("MySQL DSN must set a single loc: %q", dsn)
			}
			if tc.params != "" && (!strings.HasSuffix(dsn, "&"+tc.params) ||
				parsed.Params["custom"] != "sample/value%") {
				t.Fatalf("custom parameters did not round-trip: %q", dsn)
			}
		})
	}
}

func TestMySQLStartupVersion(t *testing.T) {
	for _, tc := range []struct {
		version                                                                        string
		renameIndex, renameColumn, share, dropConstraint, oldDatetime, returning, tidb bool
	}{
		{version: "5.5.62", renameIndex: true, renameColumn: true, share: true, dropConstraint: true, oldDatetime: true},
		{version: "5.6.51", renameIndex: true, renameColumn: true, share: true, dropConstraint: true},
		{version: "5.7.44", renameColumn: true, share: true, dropConstraint: true},
		{version: "8.4.0"},
		{version: "10.4.34-MariaDB", renameIndex: true, renameColumn: true, share: true},
		{version: "10.5.0-MariaDB", renameIndex: true, renameColumn: true, share: true, returning: true},
		{version: "8.0.11-TiDB-v8.5.0", tidb: true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			queries := 0
			pool := sql.OpenDB(
				versionConnector{query: func(_ context.Context, query string) (driver.Rows, error) {
					queries++
					require.Equal(t, "SELECT VERSION()", query)
					return &versionRows{version: tc.version}, nil
				}},
			)
			database, err := openMySQL(t.Context(), pool, "")
			require.NoError(t, err)
			defer pool.Close()
			dialect := database.Dialector.(*db.AIBaseDialector).GetDialector().(*gormmysql.Dialector)
			require.Equal(t, tc.version, dialect.ServerVersion)
			require.Equal(t, tc.renameIndex, dialect.DontSupportRenameIndex)
			require.Equal(t, tc.renameColumn, dialect.DontSupportRenameColumn)
			require.Equal(t, tc.share, dialect.DontSupportForShareClause)
			require.Equal(t, tc.dropConstraint, dialect.DontSupportDropConstraint)
			require.Equal(t, tc.oldDatetime, dialect.DisableDatetimePrecision)
			require.Equal(t, tc.tidb, dialect.DontSupportRenameColumnUnique)
			require.Equal(t, strings.Contains(tc.version, "MariaDB"), dialect.DontSupportNullAsDefaultValue)
			for _, clauses := range [][]string{
				database.Callback().Create().Clauses, database.Callback().Update().Clauses, database.Callback().Delete().Clauses,
			} {
				if tc.returning {
					require.Contains(t, clauses, "RETURNING")
				} else {
					require.NotContains(t, clauses, "RETURNING")
				}
			}
			row := struct{ ID int }{}
			create := database.Session(&gorm.Session{DryRun: true, SkipDefaultTransaction: true}).
				Table("items").
				Create(&row)
			require.NoError(t, create.Error)
			require.Equal(t, tc.returning, strings.Contains(create.Statement.SQL.String(), "RETURNING"))
			require.Equal(t, 1, queries)
		})
	}
}

func TestMySQLStartupVersionAndLocalDatetime(t *testing.T) {
	dsn := os.Getenv("SERVER_GO_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("SERVER_GO_TEST_MYSQL_DSN not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	require.NoError(t, err)
	host, portString, err := net.SplitHostPort(cfg.Addr)
	require.NoError(t, err)
	port, err := strconv.Atoi(portString)
	require.NoError(t, err)
	database, err := db.NewDB(t.Context(), &db.Config{
		Driver: db.DriverMySQL, Host: host, Port: port, User: cfg.User, Password: cfg.Passwd, DB: cfg.DBName,
	})
	require.NoError(t, err)
	pool, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	var version string
	var actual time.Time
	err = pool.QueryRowContext(t.Context(), "SELECT VERSION(), CAST('2040-03-28 08:30:00' AS DATETIME)").
		Scan(&version, &actual)
	require.NoError(t, err)
	dialect := database.Dialector.(*db.AIBaseDialector).GetDialector().(*gormmysql.Dialector)
	require.Equal(t, version, dialect.ServerVersion)
	require.Equal(t, time.Date(2040, 3, 28, 8, 30, 0, 0, time.Local), actual)
}

func TestMySQLStartupVersionQueryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	queryStarted := make(chan string, 1)
	pool := sql.OpenDB(versionConnector{query: func(queryCtx context.Context, query string) (driver.Rows, error) {
		queryStarted <- query
		<-queryCtx.Done()
		return nil, queryCtx.Err()
	}})
	t.Cleanup(func() { _ = pool.Close() })
	done := make(chan error, 1)
	go func() {
		_, err := openMySQL(ctx, pool, "")
		done <- err
	}()
	select {
	case query := <-queryStarted:
		require.Equal(t, "SELECT VERSION()", query)
	case <-time.After(time.Second):
		t.Fatal("MySQL did not query the version")
	}
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("MySQL version query did not stop on cancellation")
	}
}

type versionConnector struct {
	driver.Connector
	query func(context.Context, string) (driver.Rows, error)
}

func (c versionConnector) Connect(context.Context) (driver.Conn, error) {
	return versionConn{query: c.query}, nil
}

type versionConn struct {
	driver.Conn
	query func(context.Context, string) (driver.Rows, error)
}

func (c versionConn) QueryContext(ctx context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return c.query(ctx, query)
}

func (versionConn) Close() error { return nil }

type versionRows struct {
	version string
}

func (*versionRows) Columns() []string { return []string{"VERSION()"} }

func (*versionRows) Close() error { return nil }

func (r *versionRows) Next(values []driver.Value) error {
	if r.version == "" {
		return io.EOF
	}
	values[0], r.version = r.version, ""
	return nil
}

type mysqlStubDialect struct{ gorm.Dialector }

func (mysqlStubDialect) Name() string { return "mysql" }

type mysqlStubTx struct{ gorm.ConnPool }

func (mysqlStubTx) Commit() error { return nil }

func (mysqlStubTx) Rollback() error { return nil }

type mysqlStubPool struct{ gorm.ConnPool }

func (*mysqlStubPool) BeginTx(context.Context, *sql.TxOptions) (gorm.ConnPool, error) {
	return &mysqlStubTx{}, nil
}

func TestMySQLTransactionAborted(t *testing.T) {
	for _, tc := range []struct {
		number       uint16
		wantAttempts int
	}{
		{number: 1213, wantAttempts: 3},
		{number: 1205, wantAttempts: 1},
		{number: 1062, wantAttempts: 1},
	} {
		database := &db.DB{
			Config:    &gorm.Config{Dialector: &mysqlStubDialect{}},
			Statement: &gorm.Statement{ConnPool: &mysqlStubPool{}},
		}
		database.Statement.DB = database
		attempts := 0
		err := db.Transaction(
			context.Background(),
			database,
			db.TransactionOptions{Retry: &db.TransactionRetry{MaxAttempts: 3, Timeout: time.Second}},
			func(*db.DB) error {
				attempts++
				return &mysqldriver.MySQLError{Number: tc.number}
			},
		)
		var mysqlErr *mysqldriver.MySQLError
		if !errors.As(err, &mysqlErr) || mysqlErr.Number != tc.number {
			t.Fatalf("number=%d err=%v", tc.number, err)
		}
		if attempts != tc.wantAttempts {
			t.Fatalf("number=%d attempts=%d, want %d", tc.number, attempts, tc.wantAttempts)
		}
	}
}

func TestNewMySQLStopsAtStartupDeadline(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server := make(chan net.Conn, 1)
	go func() {
		conn, _ := listener.Accept()
		server <- conn
	}()
	t.Cleanup(func() {
		if conn := <-server; conn != nil {
			_ = conn.Close()
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	database, err := db.NewDB(ctx, &db.Config{
		Driver: db.DriverMySQL, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		User: "user", DB: "test", DSNParams: "readTimeout=2s",
	})
	if database != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("NewDB returned %v, %v", database, err)
	}
}
