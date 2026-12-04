package utils

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// JWTClaims JWT payload.
type JWTClaims struct {
	UserId   int64  `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Auth holds the auth helpers.
type Auth struct {
	jwtSecret   []byte
	tokenExpire time.Duration
}

// NewAuth creates the auth helper.
func NewAuth(jwtSecret string, tokenExpire time.Duration) *Auth {
	return &Auth{
		jwtSecret:   []byte(jwtSecret),
		tokenExpire: tokenExpire,
	}
}

// GenerateToken issues a JWT.
func (a *Auth) GenerateToken(userId int64, username string) (string, error) {
	now := time.Now()
	claims := JWTClaims{
		UserId:   userId,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(now.Add(a.tokenExpire)),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			Issuer:    "tappi-user-service",
			Subject:   fmt.Sprintf("%d", userId),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(a.jwtSecret)
}

// ParseToken parses a JWT.
func (a *Auth) ParseToken(tokenString string) (*JWTClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &JWTClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unsupported signing method: %v", token.Header["alg"])
		}
		return a.jwtSecret, nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to parse token: %w", err)
	}

	if claims, ok := token.Claims.(*JWTClaims); ok && token.Valid {
		return claims, nil
	}

	return nil, errors.New("invalid token")
}

// ValidateToken checks whether a token is valid.
func (a *Auth) ValidateToken(tokenString string) (bool, error) {
	_, err := a.ParseToken(tokenString)
	if err != nil {
		return false, err
	}
	return true, nil
}

// GetUserIdFromToken extracts the user ID from a token.
func (a *Auth) GetUserIdFromToken(tokenString string) (int64, error) {
	claims, err := a.ParseToken(tokenString)
	if err != nil {
		return 0, err
	}
	return claims.UserId, nil
}

// WellKnownDevJWTSecret is the demo secret built into the repo (the default in
// etc/*.yaml and docker-compose, visible in source). Tokens signed with it can
// impersonate any user: outside local development it must be overridden via
// the JWT_SECRET environment variable; hitting this value at startup logs a
// loud warning.
const WellKnownDevJWTSecret = "tappi-user-service-jwt-secret-key-2024"

// ValidateJWTSecret validates the JWT secret at startup: an empty secret
// (unconfigured) is rejected outright, avoiding silent token issuance with an
// empty secret that anyone could recompute.
func ValidateJWTSecret(secret string) error {
	if strings.TrimSpace(secret) == "" {
		return errors.New("JWT secret not configured: signing and verifying tokens requires an explicit secret (JWT_SECRET environment variable)")
	}
	return nil
}

// HashPassword hashes a password.
func HashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("failed to hash password: %w", err)
	}
	return string(bytes), nil
}

// CheckPassword verifies a password.
func CheckPassword(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

// ValidatePassword checks password strength.
func ValidatePassword(password string) error {
	if len(password) < 6 {
		return errors.New("password must be at least 6 characters")
	}
	if len(password) > 50 {
		return errors.New("password must not exceed 50 characters")
	}
	return nil
}

// ValidateEmail validates the email address format.
func ValidateEmail(email string) error {
	if email == "" {
		return errors.New("email must not be empty")
	}
	if len(email) > 100 {
		return errors.New("email must not exceed 100 characters")
	}
	// Simple email format check.
	if email[len(email)-4:] != ".com" && email[len(email)-3:] != ".cn" {
		return errors.New("invalid email format")
	}
	return nil
}

// ValidateUsername validates the username.
func ValidateUsername(username string) error {
	if len(username) < 3 {
		return errors.New("username must be at least 3 characters")
	}
	if len(username) > 50 {
		return errors.New("username must not exceed 50 characters")
	}
	return nil
}
