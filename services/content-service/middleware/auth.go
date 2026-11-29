package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/content-service/internal/svc"
	"github.com/zeromicro/go-zero/core/logx"
)

// AuthMiddleware JWT authentication middleware
func AuthMiddleware(svcCtx *svc.ServiceContext) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Skip paths that do not require authentication
			if skipAuth(r.Method, r.URL.Path) {
				// Read-only endpoints: auth optional (try to parse the token if present,
				// but failure does not block anonymous access)
				authHeader := r.Header.Get("Authorization")
				if strings.HasPrefix(authHeader, "Bearer ") {
					token := strings.TrimSpace(authHeader[7:])
					if token != "" {
						if claims, err := svcCtx.Auth.ParseToken(token); err == nil {
							ctx := context.WithValue(r.Context(), "user_id", claims.UserId)
							ctx = context.WithValue(ctx, "username", claims.Username)
							next.ServeHTTP(w, r.WithContext(ctx))
							return
						}
					}
				}

				next.ServeHTTP(w, r)
				return
			}

			// Get the Authorization header
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"Authentication token missing"}`))
				return
			}

			// Check the Bearer prefix
			if !strings.HasPrefix(authHeader, "Bearer ") {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"Invalid token format"}`))
				return
			}

			// Extract the token
			token := authHeader[7:]
			if token == "" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"Token cannot be empty"}`))
				return
			}

			// Verify the token
			claims, err := svcCtx.Auth.ParseToken(token)
			if err != nil {
				logx.Errorw("Token verification failed", logx.Field("error", err))
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"Invalid token"}`))
				return
			}

			// Store user info in the request context
			ctx := context.WithValue(r.Context(), "user_id", claims.UserId)
			ctx = context.WithValue(ctx, "username", claims.Username)

			// Continue processing the request
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// skipAuth checks whether authentication is skipped
func skipAuth(method, path string) bool {
	// Basic health-check endpoints are always allowed
	if path == "/ping" || path == "/health" {
		return true
	}

	// Read-only endpoints allow anonymous access
	if method != http.MethodGet {
		return false
	}

	return strings.HasPrefix(path, "/api/v1/guides") || strings.HasPrefix(path, "/api/v1/comments")
}
