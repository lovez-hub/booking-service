package identity

import (
	"crypto/rsa"
	"errors"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type Claims struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

type Authorization struct {
	parser       *jwt.Parser
	publicKey    *rsa.PublicKey
	legacySecret []byte
	writeError   func(http.ResponseWriter, int, string, string)
}

// NewAuthorization accepts old HMAC tokens only when their original secret is supplied.
func NewAuthorization(key *rsa.PublicKey, legacySecret []byte, writeError func(http.ResponseWriter, int, string, string)) *Authorization {
	methods := []string{jwt.SigningMethodRS256.Alg()}
	if len(legacySecret) != 0 {
		methods = append(methods, jwt.SigningMethodHS256.Alg())
	}
	return &Authorization{
		parser:    jwt.NewParser(jwt.WithValidMethods(methods), jwt.WithExpirationRequired()),
		publicKey: key, legacySecret: legacySecret, writeError: writeError,
	}
}

func (a *Authorization) verificationKey(t *jwt.Token) (any, error) {
	switch t.Method {
	case jwt.SigningMethodRS256:
		return a.publicKey, nil
	case jwt.SigningMethodHS256:
		if len(a.legacySecret) != 0 {
			return a.legacySecret, nil
		}
	}
	return nil, errors.New("unsupported signing method")
}

func (a *Authorization) Require(role string, next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fields := strings.Fields(r.Header.Get("Authorization"))
		if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
			a.unauthorized(w)
			return
		}
		var claims Claims
		_, err := a.parser.ParseWithClaims(fields[1], &claims, a.verificationKey)
		id, idErr := uuid.Parse(claims.UserID)
		if err != nil || len(claims.UserID) != 36 || idErr != nil || (claims.Role != RoleUser && claims.Role != RoleAdmin) {
			a.unauthorized(w)
			return
		}
		if role != "" && role != claims.Role {
			a.writeError(w, 403, "FORBIDDEN", "access forbidden")
			return
		}
		next(w, r, id.String())
	}
}

func (a *Authorization) unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	a.writeError(w, 401, "UNAUTHORIZED", "valid bearer token required")
}
