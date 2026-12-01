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
