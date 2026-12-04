package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
)

// AuthMiddleware is the JWT auth middleware: validates the Bearer token and
// injects the user info. Used for protected write endpoints (POST /games); the
// token is issued by user-service and only validated here. The signature matches
// go-zero rest.Middleware (same as the community service) so it can be attached
// to a single route via rest.WithMiddleware.
func AuthMiddleware(svcCtx *svc.ServiceContext) rest.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"missing auth token"}`))
				return
			}

			if !strings.HasPrefix(authHeader, "Bearer ") {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"invalid token format"}`))
				return
			}

			token := strings.TrimSpace(authHeader[len("Bearer "):])
			if token == "" {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"token must not be empty"}`))
				return
			}

			claims, err := svcCtx.Auth.ParseToken(token)
			if err != nil {
				logx.Errorw("token verification failed", logx.Field("error", err))
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(`{"code":401,"message":"invalid token"}`))
				return
			}

			ctx := context.WithValue(r.Context(), "user_id", claims.UserId)
			ctx = context.WithValue(ctx, "username", claims.Username)

			// Platform role (GP-103): a missing binding is treated as player; read
			// failures do not block (defaults to player).
			role := model.RolePlayer
			if role, err = svcCtx.AdminRepository.GetRole(claims.UserId); err != nil {
				logx.Errorw("failed to read platform role, treating as player", logx.Field("error", err))
				role = model.RolePlayer
			}
			ctx = context.WithValue(ctx, "role", role)

			next(w, r.WithContext(ctx))
		}
	}
}

// RequireRole is the role guard: requires the context role to hit the whitelist,
// otherwise 403. Must be attached after AuthMiddleware; player has no admin
// permissions.
func RequireRole(allowed ...string) rest.Middleware {
	allowedSet := make(map[string]bool, len(allowed))
	for _, r := range allowed {
		allowedSet[r] = true
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			role, _ := r.Context().Value("role").(string)
			if role == "" || !allowedSet[role] {
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte(`{"code":403,"message":"no permission to perform this action"}`))
				return
			}
			next(w, r)
		}
	}
}
