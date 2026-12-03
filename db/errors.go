package db

import (
	"errors"
	"fmt"

	"gorm.io/gorm"

	serrors "github.com/FlyTOmeLight/server-go/apierr"
)

func NewError(err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return serrors.ErrorResourceNotFound
	}

	if mapped, ok := mapDriverError(err); ok {
		return mapped
	}

	return fmt.Errorf("%w: %w", serrors.ErrorInternalError, err)
}

// MapSQLStateError maps PostgreSQL-compatible server error codes used by registered drivers.
func MapSQLStateError(err error) (error, bool) {
	var serverErr interface{ SQLState() string }
	if !errors.As(err, &serverErr) {
		return nil, false
	}
	switch serverErr.SQLState() {
	case "23505": // unique_violation
		return serrors.ErrorResourceIsExists, true
	case "22P02": // invalid_text_representation
		return serrors.NewInvalidParameter("invalid input syntax"), true
	default:
		return nil, false
	}
}
