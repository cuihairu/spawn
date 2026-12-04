package utils

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// JWTClaims is the JWT payload (kept consistent with
// user-service/content-service).
type JWTClaims struct {
	UserId   int64  `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Auth is the JWT authentication utility.
type Auth struct {
	jwtSecret []byte
}

// NewAuth creates the authentication utility.
func NewAuth(jwtSecret string) *Auth {
	return &Auth{jwtSecret: []byte(jwtSecret)}
}

// ParseToken parses a JWT token.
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

// ValidateToken checks whether a token is valid.
func (a *Auth) ValidateToken(tokenString string) (bool, error) {
	_, err := a.ParseToken(tokenString)
	if err != nil {
		return false, err
	}
	return true, nil
}

// GetUserIdFromToken extracts the user id from a token.
func (a *Auth) GetUserIdFromToken(tokenString string) (int64, error) {
	claims, err := a.ParseToken(tokenString)
	if err != nil {
		return 0, err
	}
	return claims.UserId, nil
}

// WellKnownDevJWTSecret is the demo secret built into the repo (the default
// in etc/*.yaml and docker-compose, visible in source). Tokens signed with it
// can impersonate any user: outside local development it must be overridden
// via the JWT_SECRET environment variable, and startup logs a loud warning
// when this value is in effect (GP-004 production hardening).
const WellKnownDevJWTSecret = "tappi-user-service-jwt-secret-key-2024"

// ValidateJWTSecret validates the JWT secret at startup: an empty secret
// (unconfigured) is rejected outright, avoiding silently issuing tokens that
// anyone could recompute with an empty key.
func ValidateJWTSecret(secret string) error {
	if strings.TrimSpace(secret) == "" {
		return errors.New("JWT secret not configured: an explicit secret is required to issue/verify tokens (environment variable JWT_SECRET)")
	}
	return nil
}
