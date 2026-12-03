// Package clickhouse registers the ClickHouse GORM driver with server-go/db.
package clickhouse

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"net"
	"net/url"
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
		if startup, ok := dialCtx.(*startupPing); ok && err == nil {
			// Native handshake and ping reads can block after the socket is open.
			stop := context.AfterFunc(dialCtx, func() { _ = conn.Close() })
			startup.connections = append(startup.connections, startupConn{Conn: conn, stop: stop})
		}
		return conn, err
	}
	pool := sql.OpenDB(chdriver.Connector(options))
	ping := &startupPing{Context: ctx}
	pingErr := pool.PingContext(ping)
	for i, conn := range ping.connections {
		conn.stop()
		if pingErr != nil || i < len(ping.connections)-1 {
			_ = conn.Close()
		}
	}
	if pingErr != nil {
		if ctx.Err() != nil {
			pingErr = errors.Join(ctx.Err(), pingErr)
		}
		return nil, errors.Join(pingErr, pool.Close())
	}
	database, err := gorm.Open(
		clickhouse.New(clickhouse.Config{DSN: dsn, Conn: pool, SkipInitializeWithVersion: true}),
		db.NewDriverGORMConfig("clickhouse", false),
	)
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	return database, nil
}

type startupPing struct {
	context.Context
	connections []startupConn
}

type startupConn struct {
	net.Conn
	stop func() bool
}
