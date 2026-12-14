package domain

import (
	"errors"
	"time"
)

var ErrInvalidCredentials = errors.New("invalid email or password")

type User struct {
	ID        string
	Email     string
	Role      string
	CreatedAt time.Time
}
