package handler

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/courier-adapter/internal/logic"
	"github.com/tappi/tappi/services/courier-adapter/internal/svc"
	"github.com/tappi/tappi/services/courier-adapter/internal/types"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// RegisterHandlers route assembly (wired by hand, same convention as
// game-catalog):
// player side: POST /games/:id/session (platform JWT), POST /session/redeem (the
// ticket itself is the credential), POST /games/:id/account/delete(+ /cancel)
// (platform JWT);
// admin side: /admin/games/:id/mapping read/write, /admin/audit (role resolved
// through game-catalog /me).
func RegisterHandlers(server *rest.Server, svcCtx *svc.ServiceContext) {
	auth := AuthMiddleware(svcCtx)

	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/healthz", Handler: HealthHandler()},
	})

	playerRoutes := []rest.Route{
		{Method: http.MethodPost, Path: "/games/:id/session", Handler: GameSessionHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/games/:id/account/delete", Handler: DeleteAccountHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/games/:id/account/delete/cancel", Handler: CancelDeleteHandler(svcCtx)},
		// GP-307 after-sales support tickets (Courier SupportProvider adapter;
		// the capability is enabled on demand — mapping capabilities.support
		// unset -> 403)
		{Method: http.MethodPost, Path: "/games/:id/support/tickets", Handler: CreateSupportTicketHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/games/:id/support/tickets", Handler: ListSupportTicketsHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/games/:id/support/tickets/:ticketId", Handler: SupportTicketDetailHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/games/:id/support/tickets/:ticketId/messages", Handler: AppendSupportTicketHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/games/:id/support/faq", Handler: SupportFaqHandler(svcCtx)},
	}
	server.AddRoutes(rest.WithMiddleware(auth, playerRoutes...))

	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/session/redeem", Handler: RedeemHandler(svcCtx)},
	})

	// S2S: payments resolves spawn_game_id -> courier scope (GP-202 integration
	// gap: the X-Courier-Game-Id/Env headers payments sends to Courier must be
	// the mapped courier_game_id+env, matching the scope bound to the client
	// token). X-Internal-Token is verified inside the handler before body
	// parsing; S2S only, not behind the gateway reverse proxy.
	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/internal/games/:id/mapping", Handler: InternalGetMappingHandler(svcCtx)},
	})

	adminRoutes := []rest.Route{
		{Method: http.MethodGet, Path: "/admin/games/:id/mapping", Handler: GetMappingHandler(svcCtx)},
		{Method: http.MethodPut, Path: "/admin/games/:id/mapping", Handler: UpsertMappingHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/audit", Handler: ListAuditHandler(svcCtx)},
	}
	server.AddRoutes(rest.WithMiddleware(auth, adminRoutes...))
}

// AuthMiddleware platform JWT auth (tokens are signed by user-service; this
// service only verifies them; same shape as game-catalog middleware/auth.go,
// additionally injecting the raw Authorization header so upstream role/email
// lookups can pass it through).
func AuthMiddleware(svcCtx *svc.ServiceContext) rest.Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if !strings.HasPrefix(authHeader, "Bearer ") {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":401,"message":"missing auth token"}`))
				return
			}
			token := strings.TrimSpace(authHeader[len("Bearer "):])
			if token == "" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":401,"message":"token must not be empty"}`))
				return
			}
			claims, err := svcCtx.Auth.ParseToken(token)
			if err != nil {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"code":401,"message":"invalid token"}`))
				return
			}
			ctx := context.WithValue(r.Context(), "user_id", claims.UserId)
			ctx = context.WithValue(ctx, "username", claims.Username)
			ctx = context.WithValue(ctx, "auth_header", authHeader)
			ctx = context.WithValue(ctx, "client_ip", clientIP(r))
			next(w, r.WithContext(ctx))
		}
	}
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// authHeaderFrom reads the raw Authorization header injected by the middleware.
func authHeaderFrom(r *http.Request) string {
	if v, ok := r.Context().Value("auth_header").(string); ok {
		return v
	}
	return ""
}

func userIDFrom(r *http.Request) int64 {
	id, _ := r.Context().Value("user_id").(int64)
	return id
}

func HealthHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}
}

func GameSessionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GameSessionRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSessionLogic(r.Context(), svcCtx).GameSession(req.Id, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func RedeemHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RedeemRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSessionLogic(r.Context(), svcCtx).Redeem(req.Ticket)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func DeleteAccountHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeleteAccountRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAccountLogic(r.Context(), svcCtx).Delete(req.Id, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func CancelDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CancelDeleteRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		if err := logic.NewAccountLogic(r.Context(), svcCtx).CancelDelete(req.Id, req.CancelToken, userIDFrom(r)); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, struct{}{})
	}
}

func GetMappingHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GameSessionRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminLogic(r.Context(), svcCtx).GetMapping(req.Id, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// InternalGetMappingHandler GET /internal/games/:id/mapping (S2S, used by
// payments): X-Internal-Token is verified before body parsing; an unset token
// always yields 403 (fail-closed). Returns courier_game_id + env so payments can
// send them as the X-Courier-Game-Id/Env headers when calling Courier (matching
// the scope bound to the client token; GP-202 integration gap).
func InternalGetMappingHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.Config.Internal.Token == "" || r.Header.Get("X-Internal-Token") != svcCtx.Config.Internal.Token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":403,"message":"forbidden"}`))
			return
		}
		var req types.GameSessionRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminLogic(r.Context(), svcCtx).GetMappingInternal(req.Id)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func UpsertMappingHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpsertMappingRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		if err := logic.NewAdminLogic(r.Context(), svcCtx).UpsertMapping(&req, authHeaderFrom(r), userIDFrom(r)); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, struct{}{})
	}
}

func ListAuditHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := logic.NewAdminLogic(r.Context(), svcCtx).ListAudit(authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// --- GP-307 after-sales support tickets (Courier SupportProvider adapter proxy) ---

func CreateSupportTicketHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateSupportTicketRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSupportLogic(r.Context(), svcCtx).Create(&req, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListSupportTicketsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SupportTicketListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSupportLogic(r.Context(), svcCtx).List(&req, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func SupportTicketDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SupportTicketPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSupportLogic(r.Context(), svcCtx).Detail(&req, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func AppendSupportTicketHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AppendSupportTicketRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSupportLogic(r.Context(), svcCtx).Append(&req, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func SupportFaqHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SupportFaqRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSupportLogic(r.Context(), svcCtx).FAQ(&req, authHeaderFrom(r), userIDFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
