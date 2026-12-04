// Package upload provides JWT validation and on-disk persistence for the
// api-gateway's unified upload entry point.
// JWT validation matches user-service's utils/auth.go: HS256, the same secret
// and the same claim field layout. Uploads land on local disk (option A);
// business services only store the returned URL.
package upload

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

// UserClaims keeps the same field layout as user-service's utils.JWTClaims;
// any change must be made on both sides.
type UserClaims struct {
	UserId   int64  `json:"user_id"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Validator parses and validates JWTs locally with the same secret as
// user-service.
type Validator struct {
	jwtSecret []byte
}

func NewValidator(secret string) *Validator {
	return &Validator{jwtSecret: []byte(secret)}
}

func (v *Validator) ParseToken(tokenString string) (*UserClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &UserClaims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unsupported signing method: %v", token.Header["alg"])
		}
		return v.jwtSecret, nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to parse token: %w", err)
	}
	if claims, ok := token.Claims.(*UserClaims); ok && token.Valid {
		return claims, nil
	}
	return nil, errors.New("invalid token")
}

// allowedTypes maps the image types accepted by magic-byte sniffing to their
// file extensions.
var allowedTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

// MaxUploadError marks a request body that exceeded the size limit.
type MaxUploadError struct{ Limit int64 }

func (e *MaxUploadError) Error() string {
	return fmt.Sprintf("upload exceeds size limit %d bytes", e.Limit)
}

// Store persists images to disk: target directory plus size limit.
type Store struct {
	Dir      string
	MaxBytes int64
}

// SaveImage pulls the named field out of the multipart form and, once the
// magic-byte check passes, stores it under a random file name in Store.Dir,
// returning the externally referenceable "/uploads/<name>" URL.
func (s *Store) SaveImage(r *http.Request, field string) (string, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, s.MaxBytes)
	file, _, err := r.FormFile(field)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return "", &MaxUploadError{Limit: s.MaxBytes}
		}
		return "", fmt.Errorf("failed to read upload content: %w", err)
	}
	defer file.Close()

	sniff := make([]byte, 512)
	n, err := file.Read(sniff)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("failed to read upload content: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("failed to read upload content: %w", err)
	}
	ext, ok := allowedTypes[http.DetectContentType(sniff[:n])]
	if !ok {
		return "", fmt.Errorf("unsupported image type, only png/jpeg/webp/gif are allowed")
	}

	name := make([]byte, 16)
	if _, err := rand.Read(name); err != nil {
		return "", fmt.Errorf("failed to generate file name: %w", err)
	}
	target := filepath.Join(s.Dir, hex.EncodeToString(name)+ext)
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create upload directory: %w", err)
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", fmt.Errorf("failed to write upload file: %w", err)
	}
	defer out.Close()
	if _, err := io.Copy(out, file); err != nil {
		os.Remove(target)
		return "", fmt.Errorf("failed to write upload file: %w", err)
	}
	return "/uploads/" + filepath.Base(target), nil
}

// fileNameRe is the allowlisted shape of upload file names: 32 hex chars plus
// a supported extension. Static hosting validates against it to rule out path
// traversal.
var fileNameRe = regexp.MustCompile(`^[0-9a-f]{32}\.(png|jpg|webp|gif)$`)

// SafeResolve validates the requested file name and returns its absolute path
// under the uploads directory; it returns an empty string when the name does not
// match the allowlist. The static hosting endpoint relies on this to reject path
// traversal and arbitrary file reads.
func SafeResolve(dir, name string) string {
	name = strings.TrimPrefix(filepath.ToSlash(name), "/")
	if strings.Contains(name, "/") || !fileNameRe.MatchString(name) {
		return ""
	}
	return filepath.Join(dir, name)
}
