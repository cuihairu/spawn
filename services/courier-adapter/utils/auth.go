package utils

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// JWTClaims the JWT payload (kept consistent with user-service/game-catalog;
// tokens are issued by user-service and this service only verifies them).
type JWTClaims struct {
	UserId   int64  `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Auth a JWT verification helper
type Auth struct {
	jwtSecret []byte
}

func NewAuth(jwtSecret string) *Auth {
	return &Auth{jwtSecret: []byte(jwtSecret)}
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

// WellKnownDevJWTSecret the repository's built-in demo secret (shared
// default with user-service and others, visible in source). Tokens signed
// with it can forge any user: outside local development it must be overridden
// by the JWT_SECRET environment variable, and hitting it at startup logs a
// loud warning (same convention as GP-004).
const WellKnownDevJWTSecret = "tappi-user-service-jwt-secret-key-2024"

// WellKnownDevCredentialKey the built-in demo binding credential encryption
// key (visible in source). What is encrypted is the delegation login random
// password, not a user password; outside local development it must be
// overridden by CREDENTIAL_KEY.
const WellKnownDevCredentialKey = "tappi-courier-adapter-credential-key-2026"

// ValidateJWTSecret validates the JWT secret at startup: an empty secret
// (unconfigured) is rejected outright.
func ValidateJWTSecret(secret string) error {
	if strings.TrimSpace(secret) == "" {
		return errors.New("JWT secret not configured: an explicit secret is required to issue/verify tokens (environment variable JWT_SECRET)")
	}
	return nil
}

// ValidateCredentialKey validates the binding credential encryption key at
// startup: an empty key cannot safely hold the Courier random password for
// delegation, so startup is refused.
func ValidateCredentialKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("credential encryption key not configured: automatic binding must store the Courier random password encrypted (environment variable CREDENTIAL_KEY)")
	}
	return nil
}
