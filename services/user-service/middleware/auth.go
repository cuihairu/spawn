package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/user-service/internal/svc"
	"github.com/zeromicro/go-zero/core/logx"
)

// AuthMiddleware JWT authentication middleware.
func AuthMiddleware(svcCtx *svc.ServiceContext) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Skip paths that do not require authentication.
			if skipAuth(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			// Read the Authorization header.
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"missing authentication token"}`))
				return
			}

			// Check the Bearer prefix.
			if !strings.HasPrefix(authHeader, "Bearer ") {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"invalid token format"}`))
				return
			}

			// Extract the token.
			token := authHeader[7:]
			if token == "" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"token must not be empty"}`))
				return
			}

			// Validate the token.
			claims, err := svcCtx.Auth.ParseToken(token)
			if err != nil {
				logx.Errorw("token verification failed", logx.Field("error", err))
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"invalid token"}`))
				return
			}

			// Store the user info in the request context.
			ctx := context.WithValue(r.Context(), "user_id", claims.UserId)
			ctx = context.WithValue(ctx, "username", claims.Username)

			// Continue processing the request.
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// skipAuth reports whether authentication is skipped for path.
func skipAuth(path string) bool {
	// Paths that do not require authentication.
	skipPaths := []string{
		"/from/",
		"/auth/register",
		"/auth/login",
		"/ping",
		"/health",
	}

	for _, skipPath := range skipPaths {
		if strings.HasPrefix(path, skipPath) {
			return true
		}
	}

	return false
}
