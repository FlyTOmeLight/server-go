package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/FlyTOmeLight/server-go/logger"
)

// gormLogger uses the logger carried by each operation's context, rather than
// storing a request or application logger on a shared database connection.
type gormLogger struct {
	level gormlogger.LogLevel
}

var _ gormlogger.Interface = gormLogger{}

func (l gormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	l.level = level
	return l
}

func (l gormLogger) Info(ctx context.Context, message string, args ...any) {
	if l.level >= gormlogger.Info {
		logger.FromContext(ctx).Infof(ctx, message, args...)
	}
}

func (l gormLogger) Warn(ctx context.Context, message string, args ...any) {
	if l.level >= gormlogger.Warn {
		logger.FromContext(ctx).Warnf(ctx, message, args...)
	}
}

func (l gormLogger) Error(ctx context.Context, message string, args ...any) {
	if l.level >= gormlogger.Error {
		logger.FromContext(ctx).Errorf(ctx, message, args...)
	}
}

func (l gormLogger) Trace(ctx context.Context, begin time.Time, query func() (string, int64), err error) {
	if l.level <= gormlogger.Silent {
		return
	}
	elapsed := time.Since(begin)
	log := logger.FromContext(ctx)
	recordNotFound := errors.Is(err, gorm.ErrRecordNotFound)
	switch {
	case err != nil && !recordNotFound && l.level >= gormlogger.Error:
		sql, rows := query()
		log.Errorf(ctx, "sql=%s rows=%d duration=%s error=%v", sql, rows, elapsed, err)
	case !recordNotFound && elapsed > 200*time.Millisecond && l.level >= gormlogger.Warn:
		sql, rows := query()
		log.Warnf(ctx, "slow sql=%s rows=%d duration=%s", sql, rows, elapsed)
	case l.level >= gormlogger.Info:
		sql, rows := query()
		log.Infof(ctx, "sql=%s rows=%d duration=%s", sql, rows, elapsed)
	}
}

func (l parameterizedGORMLogger) Trace(ctx context.Context, begin time.Time, query func() (string, int64), err error) {
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		err = l.redactError(err)
	}
	l.gormLogger.Trace(ctx, begin, query, err)
}

// Driver messages and details can contain bound values. Log only validated codes.
func (l parameterizedGORMLogger) redactError(err error) error {
	var serverErr interface{ SQLState() string }
	if errors.As(err, &serverErr) {
		if code := serverErr.SQLState(); validSQLState(code) {
			return fmt.Errorf("%T SQLSTATE=%s", serverErr, code)
		}
	}
	if extract := lookupDriverErrorCode(l.driver); extract != nil {
		if code, ok := extract(err); ok {
			return fmt.Errorf("%s error_code=%d", l.driver, code)
		}
	}
	return fmt.Errorf("%T", err)
}

func validSQLState(code string) bool {
	if len(code) != 5 {
		return false
	}
	for _, char := range code {
		if !(char >= '0' && char <= '9' || char >= 'A' && char <= 'Z') {
			return false
		}
	}
	return true
}

func (l parameterizedGORMLogger) Error(ctx context.Context, message string, args ...any) {
	args = slices.Clone(args)
	for i, arg := range args {
		if err, ok := arg.(error); ok {
			args[i] = l.redactError(err)
		}
	}
	l.gormLogger.Error(ctx, message, args...)
}
