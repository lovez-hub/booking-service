package repository

import (
	"context"

	"room-booking/services/booking/internal/domain"
)

type UserRepository interface {
	CreateUser(ctx context.Context, email, role string, passwordHash []byte) (domain.User, error)
	CredentialsByEmail(ctx context.Context, email string) (domain.Identity, []byte, error)
}
