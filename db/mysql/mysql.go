// Package mysql registers the MySQL GORM driver, error mapper, and deadlock retry classifier with server-go/db.
package mysql

import (
	"errors"
	"net"
	"regexp"
	"strconv"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	serrors "github.com/FlyTOmeLight/server-go/apierr"
	"github.com/FlyTOmeLight/server-go/db"
)

var dbOrderErrMsgRegex = regexp.MustCompile("^Unknown column '(?P<column>.+?)' in 'order clause'$")

func init() {
	db.RegisterDriver(db.DriverMySQL, newMySQL)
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
	dsn.Loc = time.UTC
	dsn.Timeout = 5 * time.Second
	dsn.ReadTimeout = 30 * time.Second
	dsn.WriteTimeout = 30 * time.Second
	dsn.InterpolateParams = true
	if config.DSNParams == "" {
		dsn.Params = map[string]string{"charset": "utf8mb4"}
		return dsn.FormatDSN()
	}
	// FormatDSN already writes a query string because ParseTime is set.
	return dsn.FormatDSN() + "&" + config.DSNParams
}

func newMySQL(config *db.Config) (*db.DB, error) {
	dialector := mysql.New(mysql.Config{DSN: mysqlDSN(config), SkipInitializeWithVersion: true})
	return gorm.Open(db.NewAIBaseDialector("mysql", dialector), db.NewDriverGORMConfig("mysql", true))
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
