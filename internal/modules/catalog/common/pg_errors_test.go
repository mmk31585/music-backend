package common

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

func TestMapPGError_PGXv5(t *testing.T) {
	dup := fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "23505"})
	assert.ErrorIs(t, MapPGError(dup), ErrConflict)

	fk := fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "23503"})
	assert.ErrorIs(t, MapPGError(fk), ErrForeignKey)

	tooLong := fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "22001"})
	assert.ErrorIs(t, MapPGError(tooLong), ErrInvalidInput)
}
