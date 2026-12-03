package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/plugin/soft_delete"
)

type BaseDataWithTenant struct {
	Pk          int64   `gorm:"primaryKey;autoIncrement"`
	ID          string  `gorm:"column:id;uniqueIndex;type:varchar(32)"`
	Name        string  `gorm:"type:varchar(64);default:'';NOT NULL"`
	Description *string `gorm:"type:varchar(2049);default:'';NOT NULL"`

	TenantID string `gorm:"column:tenant_id;type:varchar(32);default:'';NOT NULL"`
	UserID   string `gorm:"column:user_id;type:varchar(32);default:'';NOT NULL"`

	CreatedAt UTCTime               `gorm:"NOT NULL"`
	UpdatedAt UTCTime               `gorm:"NOT NULL"`
	DeletedAt soft_delete.DeletedAt `gorm:"softDelete:milli;NOT NULL"`
}

type BaseData struct {
	Pk          int64   `gorm:"primaryKey;autoIncrement"`
	ID          string  `gorm:"column:id;uniqueIndex;type:varchar(32)"`
	Name        string  `gorm:"type:varchar(64);default:'';NOT NULL"`
	Description *string `gorm:"type:varchar(2049);default:'';NOT NULL"`

	ProjectID string `gorm:"column:project_id;type:varchar(32);index;default:'';NOT NULL"`
	UserID    string `gorm:"column:user_id;type:varchar(32);default:'';NOT NULL"`

	CreatedAt UTCTime               `gorm:"NOT NULL"`
	UpdatedAt UTCTime               `gorm:"NOT NULL"`
	DeletedAt soft_delete.DeletedAt `gorm:"softDelete:milli;NOT NULL"`
}

type BaseDataWithoutDeleted struct {
	Pk          int64   `gorm:"primaryKey;autoIncrement"`
	ID          string  `gorm:"column:id;uniqueIndex;type:varchar(32)"`
	Name        string  `gorm:"type:varchar(64);default:'';NOT NULL"`
	Description *string `gorm:"type:varchar(2049);default:'';NOT NULL"`

	ProjectID string `gorm:"column:project_id;type:varchar(32);index;default:'';NOT NULL"`
	UserID    string `gorm:"column:user_id;type:varchar(32);default:'';NOT NULL"`

	CreatedAt UTCTime `gorm:"NOT NULL"`
	UpdatedAt UTCTime `gorm:"NOT NULL"`
}

type DB = gorm.DB

type parameterizedGORMLogger struct {
	gormLogger
	driver string
}

func (l parameterizedGORMLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	l.level = level
	return l
}

func (parameterizedGORMLogger) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

// NewGORMConfig builds the framework's standard GORM configuration for driver openers.
func NewGORMConfig(disableForeignKeys bool) *gorm.Config {
	return NewDriverGORMConfig("", disableForeignKeys)
}

// NewDriverGORMConfig includes the dialector's numeric error codes in redacted SQL logs.
func NewDriverGORMConfig(dialectorName string, disableForeignKeys bool) *gorm.Config {
	return &gorm.Config{
		Logger: parameterizedGORMLogger{
			gormLogger: gormLogger{level: gormlogger.Info},
			driver:     dialectorName,
		},
		DisableAutomaticPing:                     true,
		DisableForeignKeyConstraintWhenMigrating: disableForeignKeys,
	}
}

func NewDB(ctx context.Context, config *Config) (*DB, error) {
	if config == nil {
		return nil, errors.New("database config is nil")
	}
	if err := config.check(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	driverName := config.Driver
	if driverName == "" {
		driverName = DriverMySQL
	}
	opener, ok := lookupDriver(driverName)
	if !ok {
		return nil, unregisteredDriverError(driverName)
	}
	db, err := opener(ctx, config)
	if err != nil {
		return nil, err
	}

	connection, err := db.DB()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, connection.Close())
	}
	if config.MaxIdleConns > 0 {
		connection.SetMaxIdleConns(config.MaxIdleConns)
	}
	if config.MaxOpenConns > 0 {
		connection.SetMaxOpenConns(config.MaxOpenConns)
	}
	if config.ConnMaxIdleTime > 0 {
		connection.SetConnMaxIdleTime(time.Duration(config.ConnMaxIdleTime) * time.Second)
	}
	if config.ConnMaxLifeTime > 0 {
		connection.SetConnMaxLifetime(time.Duration(config.ConnMaxLifeTime) * time.Second)
	}

	return db, nil
}

func quoteLibpqValue(value string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(value) + "'"
}

// LibpqDSN formats a libpq keyword/value connection string from Config fields.
func LibpqDSN(config *Config) string {
	port := config.Port
	if port == 0 {
		port = 5432
	}
	sslMode := config.SSLMode
	if sslMode == "" {
		sslMode = "disable"
	}
	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%d sslmode=%s",
		quoteLibpqValue(config.Host), quoteLibpqValue(config.User),
		quoteLibpqValue(config.Password), quoteLibpqValue(config.DB), port, quoteLibpqValue(sslMode))
	if zone := config.TimeZone; zone != "" {
		// The GORM libpq dialectors expect unquoted time zones for timestamp codecs.
		if strings.ContainsAny(zone, " \t\r\n\\'&") {
			dsn += " TimeZone = " + quoteLibpqValue(zone)
		} else {
			dsn += " TimeZone=" + zone
		}
	}
	return dsn
}
