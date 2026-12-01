// Package mysql registers the MySQL GORM driver, error mapper, and deadlock retry classifier with server-go/db.
package mysql

import (
	"errors"
	"fmt"
	"regexp"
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
	db.RegisterTransactionAbortedChecker("mysql", transactionAborted)
}

func mysqlDSN(config *db.Config) string {
	dsn := mysqldriver.NewConfig()
	dsn.User = config.User
	dsn.Passwd = config.Password
	dsn.Net = "tcp"
	dsn.Addr = fmt.Sprintf("%s:%d", config.Host, config.Port)
	dsn.DBName = config.DB
	dsn.ParseTime = true
	dsn.Loc = time.Local
	dsn.InterpolateParams = true
	if config.DSNParams == "" {
		dsn.Params = map[string]string{"charset": "utf8mb4"}
		return dsn.FormatDSN()
	}
	// FormatDSN already writes a query string because ParseTime is set.
	return dsn.FormatDSN() + "&" + config.DSNParams
}

func newMySQL(config *db.Config) (*db.DB, error) {
	return gorm.Open(db.NewAIBaseDialector("mysql", mysql.Open(mysqlDSN(config))), db.NewGORMConfig(true))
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
