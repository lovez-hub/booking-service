package usecase

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository"
)

type Accounts struct {
	users repository.UserRepository
}

func NewAccounts(users repository.UserRepository) *Accounts {
	return &Accounts{users: users}
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	address, err := mail.ParseAddress(email)
	return email, err == nil && len(email) <= 254 && address.Address == email
}

func (a *Accounts) Register(ctx context.Context, email, password, role string) (domain.User, error) {
	email, ok := normalizeEmail(email)
	if !ok {
		return domain.User{}, fmt.Errorf("%w: expected a valid email address", domain.ErrInvalidRequest)
	}
	if role != identity.RoleUser && role != identity.RoleAdmin {
		return domain.User{}, fmt.Errorf("%w: role must be admin or user", domain.ErrInvalidRequest)
	}
	if len(password) == 0 || len(password) > 72 {
		return domain.User{}, fmt.Errorf("%w: password must contain 1 to 72 bytes", domain.ErrInvalidRequest)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return domain.User{}, fmt.Errorf("hash password: %w", err)
	}
	return a.users.CreateUser(ctx, email, role, hash)
}

func (a *Accounts) Login(ctx context.Context, email, password string) (domain.Identity, error) {
	email, ok := normalizeEmail(email)
	if !ok || len(password) == 0 || len(password) > 72 {
		return domain.Identity{}, domain.ErrInvalidCredentials
	}
	caller, hash, err := a.users.CredentialsByEmail(ctx, email)
	if errors.Is(err, domain.ErrInvalidCredentials) {
		// Spend the same bcrypt work on an unknown account as on a wrong password.
		_, hashErr := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if hashErr != nil {
			return domain.Identity{}, fmt.Errorf("hash password: %w", hashErr)
		}
		return domain.Identity{}, domain.ErrInvalidCredentials
	}
	if err != nil {
		return domain.Identity{}, err
	}
	if err := bcrypt.CompareHashAndPassword(hash, []byte(password)); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return domain.Identity{}, domain.ErrInvalidCredentials
		}
		return domain.Identity{}, errors.New("invalid stored password hash")
	}
	return caller, nil
}

func DummyIdentity(role string) (domain.Identity, error) {
	switch role {
	case identity.RoleAdmin:
		return domain.Identity{UserID: domain.AdminID, Role: role}, nil
	case identity.RoleUser:
		return domain.Identity{UserID: domain.UserID, Role: role}, nil
	default:
		return domain.Identity{}, fmt.Errorf("%w: role must be admin or user", domain.ErrInvalidRequest)
	}
}
