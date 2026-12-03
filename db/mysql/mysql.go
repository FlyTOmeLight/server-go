// Package mysql registers the MySQL GORM driver, error mapper, and deadlock retry classifier with server-go/db.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"

	serrors "github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

var dbOrderErrMsgRegex = regexp.MustCompile("^Unknown column '(?P<column>.+?)' in 'order clause'$")

func init() {
	db.RegisterContextDriver(db.DriverMySQL, newMySQL)
	db.RegisterErrorMapper("mysql", mapError)
	db.RegisterDriverErrorCode("mysql", func(err error) (int, bool) {
		var driverErr *mysqldriver.MySQLError
		if errors.As(err, &driverErr) {
			return int(driverErr.Number), true
		}
		return 0, false
	})
	db.RegisterTransactionAbortedChecker("mysql", transactionAborted)
}

func mysqlDSN(config *db.Config) string {
	dsn := mysqldriver.NewConfig()
	dsn.User = config.User
	dsn.Passwd = config.Password
	dsn.Net = "tcp"
	port := config.Port
	if port == 0 {
		port = 3306
	}
	dsn.Addr = net.JoinHostPort(config.Host, strconv.Itoa(port))
	dsn.DBName = config.DB
	dsn.ParseTime = true
	dsn.Loc = time.Local
	dsn.Timeout = 5 * time.Second
	dsn.ReadTimeout = 30 * time.Second
	dsn.WriteTimeout = 30 * time.Second
	dsn.InterpolateParams = true
	params := config.DSNParams
	if params == "" {
		dsn.Params = map[string]string{"charset": "utf8mb4"}
	}
	for param := range strings.SplitSeq(params, "&") {
		if strings.HasPrefix(param, "loc=") {
			dsn.Loc = nil
			return dsn.FormatDSN() + "&" + params
		}
	}
	if config.TimeZone != "" {
		dsn.Loc = nil
		location := "loc=" + url.QueryEscape(config.TimeZone)
		if params != "" {
			location += "&" + params
		}
		params = location
	}
	if params != "" {
		// ParseTime ensures that FormatDSN already includes a query string.
		return dsn.FormatDSN() + "&" + params
	}
	return dsn.FormatDSN()
}

func newMySQL(ctx context.Context, config *db.Config) (*db.DB, error) {
	dsn := mysqlDSN(config)
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	return openMySQL(ctx, pool, dsn)
}

// openMySQL takes ownership of pool, including on failure.
func openMySQL(ctx context.Context, pool *sql.DB, dsn string) (*db.DB, error) {
	var version string
	if err := pool.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		return nil, errors.Join(fmt.Errorf("query MySQL server version: %w", err), pool.Close())
	}
	config, withReturning := mysqlVersionConfig(version)
	config.DSN, config.Conn = dsn, pool
	dialector := db.NewAIBaseDialector("mysql", mysql.New(config))
	database, err := gorm.Open(dialector, db.NewDriverGORMConfig("mysql", true))
	if err != nil {
		return nil, errors.Join(err, pool.Close())
	}
	if withReturning {
		if err := enableMySQLReturning(database); err != nil {
			return nil, errors.Join(err, pool.Close())
		}
	}
	return database, nil
}

func enableMySQLReturning(database *gorm.DB) error {
	registered := database.Callback()
	create, update, deleteRow := registered.Create(), registered.Update(), registered.Delete()
	config := &callbacks.Config{
		CreateClauses: append(slices.Clone(create.Clauses), "RETURNING"),
		UpdateClauses: append(slices.Clone(update.Clauses), "RETURNING"),
		DeleteClauses: append(slices.Clone(deleteRow.Clauses), "RETURNING"),
	}
	create.Clauses, update.Clauses, deleteRow.Clauses = config.CreateClauses, config.UpdateClauses, config.DeleteClauses
	// GORM's callback functions capture RETURNING support when created.
	return errors.Join(
		create.Replace("gorm:create", callbacks.Create(config)),
		update.Replace("gorm:update", callbacks.Update(config)),
		deleteRow.Replace("gorm:delete", callbacks.Delete(config)),
	)
}

// Match the version-dependent options in gorm.io/driver/mysql's Initialize.
func mysqlVersionConfig(version string) (mysql.Config, bool) {
	config := mysql.Config{ServerVersion: version, SkipInitializeWithVersion: true}
	config.DontSupportRenameColumnUnique = strings.Contains(version, "TiDB")
	if strings.Contains(version, "MariaDB") {
		config.DontSupportRenameIndex = true
		config.DontSupportRenameColumn = true
		config.DontSupportForShareClause = true
		config.DontSupportNullAsDefaultValue = true
		var major, minor int
		_, _ = fmt.Sscanf(version, "%d.%d", &major, &minor)
		return config, major > 10 || major == 10 && minor >= 5
	}
	if strings.HasPrefix(version, "5.") {
		config.DontSupportRenameIndex = !strings.HasPrefix(version, "5.7.")
		config.DontSupportRenameColumn = true
		config.DontSupportForShareClause = true
		config.DontSupportDropConstraint = true
		config.DisableDatetimePrecision = config.DontSupportRenameIndex && !strings.HasPrefix(version, "5.6.")
	}
	return config, false
}

func mapError(err error) (error, bool) {
	var mysqlErr *mysqldriver.MySQLError
	if !errors.As(err, &mysqlErr) {
		return nil, false
	}
	switch mysqlErr.Number {
	case 1062:
		return serrors.ErrorResourceIsExists, true
	case 1366:
		return serrors.ErrorIncorrectString, true
	case 1054:
		m := dbOrderErrMsgRegex.FindStringSubmatch(mysqlErr.Message)
		if len(m) > dbOrderErrMsgRegex.NumSubexp() {
			return serrors.NewInvalidParameter("Unknown field used in orderBy"), true
		}
	}
	return nil, false
}

func transactionAborted(err error) bool {
	var serverErr *mysqldriver.MySQLError
	return errors.As(err, &serverErr) && serverErr.Number == 1213
}
