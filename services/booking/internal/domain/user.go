package domain

const (
	AdminID = "00000000-0000-4000-8000-000000000001"
	UserID  = "00000000-0000-4000-8000-000000000002"
)

type Identity struct {
	UserID string
	Role   string
}
