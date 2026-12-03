// Package clickhouse registers the ClickHouse GORM driver with server-go/db.
package clickhouse

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"time"

	chdriver "github.com/ClickHouse/clickhouse-go/v2"
	"gorm.io/driver/clickhouse"
	"gorm.io/gorm"

	"github.com/FlyTOmeLight/server-go/db"
)

func init() {
	db.RegisterContextDriver(db.DriverClickHouse, newClickHouse)
	db.RegisterDriverErrorCode("clickhouse", func(err error) (int, bool) {
		var exception *chdriver.Exception
		if errors.As(err, &exception) {
			return int(exception.Code), true
		}
		return 0, false
	})
}

func clickhouseDSN(config *db.Config) (string, error) {
	query, err := url.ParseQuery(config.DSNParams)
	if err != nil {
		return "", err
	}
	query.Set("database", config.DB)
	query.Set("username", config.User)
	query.Set("password", config.Password)
	port := config.Port
	if port == 0 {
		port = 9000
	}
	dsn := url.URL{
		Scheme:   "tcp",
		Host:     net.JoinHostPort(config.Host, strconv.Itoa(port)),
		RawQuery: query.Encode(),
	}
	return dsn.String(), nil
}

func newClickHouse(ctx context.Context, config *db.Config) (*db.DB, error) {
	dsn, err := clickhouseDSN(config)
	if err != nil {
		return nil, err
	}
	options, err := chdriver.ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	if options.DialTimeout == 0 {
		options.DialTimeout = 30 * time.Second
	}
	options.DialContext = func(dialCtx context.Context, address string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: options.DialTimeout}
		var conn net.Conn
		var err error
		if options.TLS != nil {
			conn, err = (&tls.Dialer{NetDialer: dialer, Config: options.TLS}).DialContext(
				dialCtx,
				"tcp",
				address,
			)
		} else {
			conn, err = dialer.DialContext(dialCtx, "tcp", address)
		}
		if startup, ok := dialCtx.(*startupQuery); ok && err == nil {
			// Native handshake and query reads can block after the socket is open.
			stop := context.AfterFunc(dialCtx, func() { _ = conn.Close() })
			startup.connections = append(startup.connections, startupConn{Conn: conn, stop: stop})
		}
		return conn, err
	}
	pool := sql.OpenDB(chdriver.Connector(options))
	return openClickHouse(ctx, pool, dsn)
}

// openClickHouse takes ownership of pool, including on failure.
func openClickHouse(ctx context.Context, pool *sql.DB, dsn string) (*db.DB, error) {
	startup := &startupQuery{Context: ctx}
	var version string
	err := pool.QueryRowContext(startup, "SELECT version()").Scan(&version)
	for i, conn := range startup.connections {
		if !conn.stop() || err != nil || i < len(startup.connections)-1 {
			_ = conn.Close()
		}
	}
	if err := errors.Join(err, ctx.Err()); err != nil {
		return nil, errors.Join(fmt.Errorf("query ClickHouse server version: %w", err), pool.Close())
	}
	config := clickhouseVersionConfig(version)
	config.DSN, config.Conn = dsn, pool
	dialector := &clickhouse.Dialector{Config: &config, Version: version}
	database, err := gorm.Open(dialector, db.NewDriverGORMConfig("clickhouse", false))
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	return database, nil
}

// Match the capability cutoffs in gorm.io/driver/clickhouse's Initialize.
var clickhouseReleaseVersion = regexp.MustCompile(`^v?(\d+(?:\.\d+)*)(?:\+[0-9A-Za-z~\x2d]+(?:\.[0-9A-Za-z~\x2d]+)*)?$`)

func clickhouseVersionConfig(version string) clickhouse.Config {
	config := clickhouse.Config{SkipInitializeWithVersion: true}
	if match := clickhouseReleaseVersion.FindStringSubmatch(version); match != nil {
		var major, minor int
		_, _ = fmt.Sscanf(match[1], "%d.%d", &major, &minor)
		config.DontSupportRenameColumn = major < 20 || major == 20 && minor < 4
		config.DontSupportColumnPrecision = major < 21 || major == 21 && minor < 11
	}
	return config
}

type startupQuery struct {
	context.Context
	connections []startupConn
}

type startupConn struct {
	net.Conn
	stop func() bool
}
