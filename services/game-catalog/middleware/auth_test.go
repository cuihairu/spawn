package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/model"
	"github.com/tappi/tappi/services/game-catalog/utils"

	_ "github.com/mattn/go-sqlite3"
)

const testSecret = "unit-test-secret"

// newTestSvcCtx 构造中间件用到的 Auth 与角色存取（内存 SQLite），
// 覆盖 AuthMiddleware 读取平台角色路径。
func newTestSvcCtx() *svc.ServiceContext {
	db, err := sql.Open("sqlite3", "file::memory:?cache=shared")
	if err != nil {
		panic(err)
	}
	admin := model.NewAdminModel(db)
	if err := admin.CreateAdminTables(); err != nil {
		panic(err)
	}
	return &svc.ServiceContext{Auth: utils.NewAuth(testSecret), AdminRepository: admin}
}

func signToken(t *testing.T, secret string, claims utils.JWTClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func validClaims() utils.JWTClaims {
	return utils.JWTClaims{
		UserId:   42,
		Username: "alice",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
}

// runMiddleware 穿透被测中间件；next 记录透传后的上下文值。
func runMiddleware(t *testing.T, svcCtx *svc.ServiceContext, header string) (*httptest.ResponseRecorder, *int64, *string, bool) {
	t.Helper()

	var gotUserID int64
	var gotUsername string
	reached := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		if v, ok := r.Context().Value("user_id").(int64); ok {
			gotUserID = v
		}
		if v, ok := r.Context().Value("username").(string); ok {
			gotUsername = v
		}
		w.WriteHeader(http.StatusOK)
	})

	handler := AuthMiddleware(svcCtx)(next)

	req := httptest.NewRequest(http.MethodPost, "/games", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)

	return rr, &gotUserID, &gotUsername, reached
}

func TestAuthMiddleware_MissingHeader(t *testing.T) {
	rr, _, _, reached := runMiddleware(t, newTestSvcCtx(), "")

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rr.Code)
	}
	if got := rr.Body.String(); got != `{"code":401,"message":"missing auth token"}` {
		t.Fatalf("body = %q", got)
	}
	if reached {
		t.Fatal("next handler must not be reached without a token")
	}
}

func TestAuthMiddleware_InvalidPrefix(t *testing.T) {
	rr, _, _, reached := runMiddleware(t, newTestSvcCtx(), "Basic dXNlcjpwYXNz")

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rr.Code)
	}
	if got := rr.Body.String(); got != `{"code":401,"message":"invalid token format"}` {
		t.Fatalf("body = %q", got)
	}
	if reached {
		t.Fatal("next handler must not be reached with a malformed scheme")
	}
}

func TestAuthMiddleware_EmptyToken(t *testing.T) {
	rr, _, _, reached := runMiddleware(t, newTestSvcCtx(), "Bearer   ")

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rr.Code)
	}
	if got := rr.Body.String(); got != `{"code":401,"message":"token must not be empty"}` {
		t.Fatalf("body = %q", got)
	}
	if reached {
		t.Fatal("next handler must not be reached with an empty token")
	}
}

func TestAuthMiddleware_InvalidToken(t *testing.T) {
	svcCtx := newTestSvcCtx()
	rr, _, _, reached := runMiddleware(t, svcCtx, "Bearer "+signToken(t, "wrong-secret", validClaims()))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rr.Code)
	}
	if got := rr.Body.String(); got != `{"code":401,"message":"invalid token"}` {
		t.Fatalf("body = %q", got)
	}
	if reached {
		t.Fatal("next handler must not be reached with an invalid token")
	}
}

func TestAuthMiddleware_ExpiredToken(t *testing.T) {
	expired := validClaims()
	expired.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))

	rr, _, _, reached := runMiddleware(t, newTestSvcCtx(), "Bearer "+signToken(t, testSecret, expired))

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rr.Code)
	}
	if got := rr.Body.String(); got != `{"code":401,"message":"invalid token"}` {
		t.Fatalf("body = %q", got)
	}
	if reached {
		t.Fatal("next handler must not be reached with an expired token")
	}
}

func TestAuthMiddleware_ValidToken(t *testing.T) {
	rr, userID, username, reached := runMiddleware(t, newTestSvcCtx(), "Bearer "+signToken(t, testSecret, validClaims()))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if !reached {
		t.Fatal("next handler must be reached with a valid token")
	}
	if *userID != 42 {
		t.Fatalf("ctx user_id = %d, want 42", *userID)
	}
	if *username != "alice" {
		t.Fatalf("ctx username = %q, want alice", *username)
	}
}

// TestRequireRole 角色守卫：命中白名单放行，否则 403；player 无管理权限。
func TestRequireRole(t *testing.T) {
	run := func(role string, allowed ...string) (int, bool) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req = req.WithContext(context.WithValue(req.Context(), "role", role))
		reached := false
		RequireRole(allowed...)(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.WriteHeader(http.StatusOK)
		})(rec, req)
		return rec.Code, reached
	}

	if code, reached := run("operator", "platform_admin", "operator"); code != http.StatusOK || !reached {
		t.Fatalf("operator allowed: code=%d reached=%v", code, reached)
	}
	if code, reached := run("player", "platform_admin", "operator"); code != http.StatusForbidden || reached {
		t.Fatalf("player blocked: code=%d reached=%v", code, reached)
	}
	if code, _ := run("", "operator"); code != http.StatusForbidden {
		t.Fatalf("empty role: code=%d", code)
	}
}
