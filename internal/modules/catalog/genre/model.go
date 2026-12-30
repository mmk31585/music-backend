package genre

import (
	"time"

	"github.com/google/uuid"
)

type Genre struct {
	ID           uuid.UUID `db:"id" json:"id"`
	Name         string    `db:"name" json:"name"`
	NameFa       *string   `db:"name_fa" json:"name_fa,omitempty"`
	Slug         string    `db:"slug" json:"slug"`
	IsOnboarding bool      `db:"is_onboarding" json:"is_onboarding"`
	CreatedAt    time.Time `db:"created_at" json:"created_at"`
}

type CreateRequest struct {
	Name         string  `db:"name" json:"name" validate:"required,min=2,max=100"`
	NameFa       *string `db:"name_fa" json:"name_fa,omitempty" validate:"omitempty,min=2,max=100"`
	IsOnboarding *bool   `db:"is_onboarding" json:"is_onboarding,omitempty"`
}

type UpdateRequest struct {
	Name         *string `db:"name" json:"name" validate:"omitempty,min=2,max=100"`
	NameFa       *string `db:"name_fa" json:"name_fa,omitempty" validate:"omitempty,min=2,max=100"`
	IsOnboarding *bool   `db:"is_onboarding" json:"is_onboarding,omitempty"`
}
