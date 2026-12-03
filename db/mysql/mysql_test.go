package mysql

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func TestMySQLDSN(t *testing.T) {
	for _, tc := range []struct {
		name              string
		params            string
		charset           string
		location          string
		dial, read, write time.Duration
	}{
		{
			name: "defaults", charset: "utf8mb4", location: "UTC",
			dial: 5 * time.Second, read: 30 * time.Second, write: 30 * time.Second,
		},
		{
			name: "custom params", charset: "utf8", location: "Asia/Shanghai",
			params: "charset=utf8&custom=sample%2Fvalue%25&loc=Asia%2FShanghai&timeout=100ms&readTimeout=0s&writeTimeout=2s",
			dial:   100 * time.Millisecond, write: 2 * time.Second,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := &db.Config{
				Host: "localhost", Port: 0, User: "test",
				Password: `p%@/'\ ass`, DB: "db/name?% @", DSNParams: tc.params,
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
			if tc.params != "" && (!strings.HasSuffix(dsn, "&"+tc.params) ||
				parsed.Params["custom"] != "sample/value%") {
				t.Fatalf("custom parameters did not round-trip: %q", dsn)
			}
		})
	}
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
