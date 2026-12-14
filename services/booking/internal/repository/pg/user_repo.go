package pg

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"room-booking/services/booking/internal/domain"
)

func (s *Store) CreateUser(ctx context.Context, email, role string, passwordHash []byte) (domain.User, error) {
	var user domain.User
	// New email addresses are already canonical. Also reserve addresses on legacy
	// rows, which may have mixed case and have no password credential.
	err := s.pool.QueryRow(ctx, `INSERT INTO users (id, email, role, password_hash)
		SELECT gen_random_uuid(), $1, $2, $3
		WHERE NOT EXISTS (SELECT 1 FROM users WHERE lower(email) = $1 AND password_hash IS NULL)
		ON CONFLICT (email) DO NOTHING
		RETURNING id, email, role, created_at`, email, role, passwordHash).
		Scan(&user.ID, &user.Email, &user.Role, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, fmt.Errorf("%w: email is already registered", domain.ErrInvalidRequest)
	}
	user.CreatedAt = user.CreatedAt.UTC()
	return user, err
}

func (s *Store) CredentialsByEmail(ctx context.Context, email string) (domain.Identity, []byte, error) {
	var caller domain.Identity
	var hash []byte
	err := s.pool.QueryRow(ctx, `SELECT id, role, password_hash FROM users
		WHERE email = $1 AND password_hash IS NOT NULL`, email).Scan(&caller.UserID, &caller.Role, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Identity{}, nil, domain.ErrInvalidCredentials
	}
	return caller, hash, err
}
