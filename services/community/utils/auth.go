package utils

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// JWTClaims is the JWT payload (kept in sync with user-service/content-service)
type JWTClaims struct {
	UserId   int64  `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Auth is the JWT authentication tool
type Auth struct {
	jwtSecret []byte
}

func NewAuth(jwtSecret string) *Auth {
	return &Auth{jwtSecret: []byte(jwtSecret)}
}

// WellKnownDevJWTSecret is the repo's built-in demo secret (the default in
// etc/*.yaml and docker-compose, visible in the source). Tokens signed
// with it can forge any user: it must be overridden with the
// JWT_SECRET env var outside local development, and startup warns loudly
// when this value is hit.
const WellKnownDevJWTSecret = "tappi-user-service-jwt-secret-key-2024"

// ValidateJWTSecret validates the JWT secret at startup: an empty secret (unconfigured) is
// rejected outright, avoiding silently accepting tokens that anyone can recompute.
func ValidateJWTSecret(secret string) error {
	if strings.TrimSpace(secret) == "" {
		return errors.New("JWT secret not configured: token validation needs an explicit secret (env var JWT_SECRET)")
	}
	return nil
}

func (a *Auth) ParseToken(tokenString string) (*JWTClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &JWTClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unsupported signing method: %v", token.Header["alg"])
		}
		return a.jwtSecret, nil
	})
	if err != nil {
		return nil, fmt.Errorf("parse token: %w", err)
	}

	claims, ok := token.Claims.(*JWTClaims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token")
	}

	if claims.ExpiresAt != nil && claims.ExpiresAt.Before(time.Now()) {
		return nil, errors.New("token expired")
	}

	return claims, nil
}
