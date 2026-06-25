package session

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const defaultTokenTTL = 5 * time.Minute

var errInvalidSessionToken = errors.New("invalid session token")

type Claims struct {
	NodeID   string `json:"node_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

type Broker struct {
	secret string
	ttl    time.Duration
	now    func() time.Time
}

func NewBroker(secret string) *Broker {
	return &Broker{
		secret: secret,
		ttl:    defaultTokenTTL,
		now:    time.Now,
	}
}

func (b *Broker) Mint(nodeID, username string) (string, error) {
	claims := Claims{
		NodeID:   nodeID,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(b.now().Add(b.ttl)),
			IssuedAt:  jwt.NewNumericDate(b.now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(b.secret))
}

func (b *Broker) Parse(token string) (*Claims, error) {
	parsed, err := jwt.ParseWithClaims(token, &Claims{}, func(*jwt.Token) (interface{}, error) {
		return []byte(b.secret), nil
	})
	if err != nil {
		return nil, err
	}

	claims, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		return nil, errInvalidSessionToken
	}

	return claims, nil
}
