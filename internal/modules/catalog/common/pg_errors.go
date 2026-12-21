package common

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

func MapPGError(err error) error {
	if err == nil {
		return nil
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}

	switch pgErr.Code {
	case "23505":
		return ErrConflict
	case "23503":
		return ErrForeignKey
	case "22001", "23502", "23514":
		return ErrInvalidInput
	default:
		return err
	}
}
