package db

import (
	"errors"
	"fmt"
)

const (
	DriverMySQL      = "MySQL"
	DriverSQLite     = "SQLite"
	DriverPostgreSQL = "PostgreSQL"
	DriverClickHouse = "ClickHouse"
	DriverKingbase   = "Kingbase"
	DriverGaussDB    = "GaussDB"
)

type Config struct {
	Driver string

	// DSN is an optional PostgreSQL connection string or URL.
	DSN string

	Host            string
	Port            int
	User            string
	Password        string
	DSNParams       string
	SSLMode         string // libpq SSL mode, defaults to disable
	TimeZone        string // libpq session time zone, defaults to Asia/Shanghai
	ConnMaxIdleTime int
	ConnMaxLifeTime int
	MaxIdleConns    int
	MaxOpenConns    int
	DB              string
	AutoMigrate     bool
}

func (c *Config) check() error {
	switch {
	case c.Port < 0 || c.Port > 65535:
		return errors.New("DBConfig.Port must be between 0 and 65535")
	case c.MaxIdleConns < 0:
		return errors.New("DBConfig.MaxIdleConns must be non-negative")
	case c.MaxOpenConns < 0:
		return errors.New("DBConfig.MaxOpenConns must be non-negative")
	case c.ConnMaxIdleTime < 0:
		return errors.New("DBConfig.ConnMaxIdleTime must be non-negative")
	case c.ConnMaxLifeTime < 0:
		return errors.New("DBConfig.ConnMaxLifeTime must be non-negative")
	}

	switch c.Driver {
	case DriverSQLite:
		if c.DB == "" {
			return errors.New("DBConfig.DB is empty")
		}
		return nil
	case DriverPostgreSQL:
		if c.DSN != "" {
			return nil
		}
	case "", DriverMySQL, DriverClickHouse, DriverKingbase, DriverGaussDB:
	default:
		return fmt.Errorf("unsupported database driver: %s", c.Driver)
	}
	if c.Host == "" {
		return errors.New("DBConfig.Host is empty")
	}
	if c.User == "" {
		return errors.New("DBConfig.User is empty")
	}
	if c.DB == "" {
		return errors.New("DBConfig.DB is empty")
	}
	return nil
}
