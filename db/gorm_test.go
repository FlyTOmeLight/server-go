package db

import (
	"strings"
	"testing"
)

func TestNewDBRejectsNegativePoolSettings(t *testing.T) {
	for _, tc := range []struct {
		field string
		set   func(*Config)
	}{
		{field: "MaxIdleConns", set: func(c *Config) { c.MaxIdleConns = -1 }},
		{field: "MaxOpenConns", set: func(c *Config) { c.MaxOpenConns = -1 }},
		{field: "ConnMaxIdleTime", set: func(c *Config) { c.ConnMaxIdleTime = -1 }},
		{field: "ConnMaxLifeTime", set: func(c *Config) { c.ConnMaxLifeTime = -1 }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			config := &Config{Driver: DriverSQLite, DB: ":memory:"}
			tc.set(config)
			database, err := NewDB(t.Context(), config)
			want := "DBConfig." + tc.field + " must be non-negative"
			if database != nil || err == nil || err.Error() != want {
				t.Fatalf("NewDB returned database=%v, error=%v, want %q", database, err, want)
			}
		})
	}
}

func TestNewDBUnregisteredDriver(t *testing.T) {
	registryMu.Lock()
	saved, had := drivers[DriverClickHouse]
	delete(drivers, DriverClickHouse)
	registryMu.Unlock()
	if had {
		t.Cleanup(func() {
			RegisterContextDriver(DriverClickHouse, saved)
		})
	}
	database, err := NewDB(
		t.Context(),
		&Config{Driver: DriverClickHouse, Host: "localhost", Port: 9000, User: "u", Password: "p", DB: "d"},
	)
	if database != nil || err == nil || !strings.Contains(err.Error(), "db/clickhouse") {
		t.Fatalf("NewDB returned database=%v, err=%v, want unregistered hint", database, err)
	}
}

func TestConfigPortAndPassword(t *testing.T) {
	for _, driver := range []string{DriverMySQL, DriverPostgreSQL, DriverKingbase, DriverGaussDB, DriverClickHouse} {
		t.Run(driver, func(t *testing.T) {
			config := Config{Driver: driver, Host: "localhost", User: "local", DB: "test"}
			for _, port := range []int{0, 1, 65535} {
				config.Port = port
				if err := config.check(); err != nil {
					t.Errorf("port %d with empty password rejected: %v", port, err)
				}
			}
			for _, port := range []int{-1, 65536} {
				config.Port = port
				if err := config.check(); err == nil {
					t.Errorf("out-of-range port %d accepted", port)
				}
			}
		})
	}
}
