package app

import (
	"context"
	"errors"
	"time"

	"room-booking/internal/identity"
	"room-booking/services/booking/internal/config"
	"room-booking/services/booking/internal/domain"
	"room-booking/services/booking/internal/repository/pg"
	"room-booking/services/booking/internal/usecase"
)

// CreateAdmin provisions a new account in an initialized database without an HTTP endpoint.
func CreateAdmin(ctx context.Context, cfg config.Config, email, password string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := openDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	accounts := usecase.NewAccounts(pg.New(db))
	_, err = accounts.Register(ctx, email, password, identity.RoleAdmin)
	if err != nil && !errors.Is(err, domain.ErrInvalidRequest) {
		return errors.New("could not confirm creation, check login and database availability")
	}
	return err
}
