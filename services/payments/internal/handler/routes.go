package handler

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/payments/internal/channel"
	"github.com/tappi/tappi/services/payments/internal/logic"
	"github.com/tappi/tappi/services/payments/internal/svc"
	"github.com/tappi/tappi/services/payments/internal/types"
	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// RegisterHandlers route wiring: player payment surface (platform JWT,
// scope=path gameId), product config admin surface (role via game-catalog
// /me), channel S2S callback (signature verification seam).
func RegisterHandlers(server *rest.Server, svcCtx *svc.ServiceContext) {
	auth := AuthMiddleware(svcCtx)

	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/healthz", Handler: HealthHandler()},
	})

	// Player surface: order creation / order lookup / my orders / purchasable
	// SKUs (Bearer forwarded to Courier, ownership lives on the Courier side).
	playerRoutes := []rest.Route{
		{Method: http.MethodPost, Path: "/games/:gameId/orders", Handler: CreateOrderHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/games/:gameId/orders/:orderId", Handler: GetOrderHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/games/:gameId/orders", Handler: ListMyOrdersHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/games/:gameId/skus", Handler: ListSkusHandler(svcCtx)},
		// GP-305 player surface: claim / my coupons (platform JWT)
		{Method: http.MethodPost, Path: "/coupons/:id/claim", Handler: ClaimCouponHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/coupons/my", Handler: MyCouponsHandler(svcCtx)},
	}
	server.AddRoutes(rest.WithMiddleware(auth, playerRoutes...))

	// Admin surface: product config + delivery endpoints / redelivery +
	// order projection lookup / audit / refund adapters (platform_admin/operator)
	adminRoutes := []rest.Route{
		{Method: http.MethodPost, Path: "/admin/products/:id", Handler: CreateProductHandler(svcCtx)},
		{Method: http.MethodPatch, Path: "/admin/products/:id/enabled", Handler: SetProductEnabledHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/games/:gameId/products", Handler: ListProductsHandler(svcCtx)},
		// GP-202 deploy-surface SKU registration: register / re-price the game's
		// product price table into teller via the Courier admin surface (unwired
		// 503 lives on the payments side).
		{Method: http.MethodPost, Path: "/admin/games/:gameId/products/sync", Handler: SyncSkusHandler(svcCtx)},
		{Method: http.MethodPut, Path: "/admin/games/:gameId/delivery", Handler: SetDeliveryEndpointHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/games/:gameId/delivery", Handler: GetDeliveryEndpointHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/deliveries", Handler: ListDeliveriesHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/deliveries/:orderId/redeliver", Handler: RedeliverHandler(svcCtx)},
		{Method: http.MethodPatch, Path: "/admin/deliveries/:orderId/target", Handler: BackfillTargetHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/orders", Handler: AdminListOrdersHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/orders/:orderId", Handler: AdminGetOrderHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/orders/:orderId/refund", Handler: CreateRefundHandler(svcCtx)},
		// GP-204 broken-order reconciliation redelivery (executed synchronously
		// by the Courier admin surface; Courier is authoritative for the PAID
		// state, shipped/closed returns 409 without a second delivery; unwired
		// fails closed with 503 rather than faking success)
		{Method: http.MethodPost, Path: "/admin/orders/:orderId/redeliver", Handler: CourierRedeliverHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/refunds", Handler: ListRefundsHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/audit", Handler: ListAuditHandler(svcCtx)},
		// GP-205 vendor statements: generate / list / detail / settlement entry /
		// confirm / export (confirm first, never auto-payment)
		{Method: http.MethodPost, Path: "/admin/statements", Handler: GenerateStatementHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/statements", Handler: ListStatementsHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/statements/:id", Handler: GetStatementHandler(svcCtx)},
		{Method: http.MethodPut, Path: "/admin/statements/:id/settlement", Handler: UpdateSettlementHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/statements/:id/confirm", Handler: ConfirmStatementHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/statements/:id/resolve", Handler: ResolveDisputeHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/statements/:id/disputes", Handler: DisputeRoundsHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/statements/:id/export", Handler: ExportStatementHandler(svcCtx)},
		// GP-305 coupon admin surface: definitions / state machine / list /
		// detail (platform_admin/operator)
		{Method: http.MethodPost, Path: "/admin/coupons", Handler: CreateCouponHandler(svcCtx)},
		{Method: http.MethodPut, Path: "/admin/coupons/:id", Handler: UpdateCouponHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/coupons/:id/publish", Handler: PublishCouponHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/coupons/:id/disable", Handler: DisableCouponHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/admin/coupons/:id/revise", Handler: ReviseCouponHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/coupons", Handler: ListCouponsHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/admin/coupons/:id", Handler: GetCouponHandler(svcCtx)},
	}
	server.AddRoutes(rest.WithMiddleware(auth, adminRoutes...))

	// Partner self-service surface (GP-404 F12/F23): statement confirmation and
	// settlement differences, role partner + row-level isolation on the
	// game-catalog-bound partner_id (requirePartnerRole decides authoritatively
	// inside logic; shares the same AuthMiddleware that parses the token with
	// adminRoutes).
	partnerRoutes := []rest.Route{
		{Method: http.MethodGet, Path: "/partner/statements", Handler: PartnerListStatementsHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/partner/statements/differences", Handler: PartnerStatementDifferencesHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/partner/statements/:id", Handler: PartnerGetStatementHandler(svcCtx)},
		{Method: http.MethodGet, Path: "/partner/statements/:id/export", Handler: PartnerExportStatementHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/partner/statements/:id/confirm", Handler: PartnerConfirmStatementHandler(svcCtx)},
		{Method: http.MethodPost, Path: "/partner/statements/:id/dispute", Handler: PartnerDisputeStatementHandler(svcCtx)},
	}
	server.AddRoutes(rest.WithMiddleware(auth, partnerRoutes...))

	// Channel S2S callback: signature verification before body parsing
	// (payment.md security boundary 2), no Bearer
	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/callback/:channel", Handler: CallbackHandler(svcCtx)},
	})

	// Delivery dispatch webhook (GP-203): landing surface for the teller Deliver
	// hook signature, S2S-only, not reverse-proxied by the gateway;
	// verification before body parsing.
	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/internal/deliveries", Handler: DispatchHandler(svcCtx)},
	})

	// S2S order fact lookup (GP-307): courier-adapter after-sales tickets get
	// strict orderId ownership validation, dedicated and not reverse-proxied by
	// the gateway.
	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/internal/orders/:orderId", Handler: InternalGetOrderHandler(svcCtx)},
	})
}

// AuthMiddleware platform JWT authentication (issued by user-service, this
// service only verifies; injects the raw Authorization header for role /me
// lookups).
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

func authHeaderFrom(r *http.Request) string {
	if v, ok := r.Context().Value("auth_header").(string); ok {
		return v
	}
	return ""
}

// courierAuthFrom extracts the Courier session token carried by the client
// (GP-202 decision: client carries a Courier token). After the client obtains a
// scope-bound Courier accessToken via GP-201 proxy login / ticket exchange, it
// passes it in the X-Courier-Authorization header with order/order-request
// calls; this service forwards it to Courier verbatim and never forwards the
// platform JWT — the platform token carries no scope, Courier RequireAuth only
// accepts self-signed opaque tokens, so forwarding the platform JWT would
// always 502 with "auth: invalid credentials", violating the onboarding
// design §1 red line "do not assume JWT interoperability. Spawn only proxies
// logins". Values look like "Bearer <courier accessToken>"; a bare token gets
// the prefix auto-added (tolerant), and a missing value returns an empty
// string that the logic layer rejects fail-closed.
func courierAuthFrom(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("X-Courier-Authorization"))
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(strings.ToLower(v), "bearer ") {
		return "Bearer " + v
	}
	return v
}

func HealthHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}
}

func CreateOrderHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateOrderRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewOrderLogic(r.Context(), svcCtx).CreateOrder(&req, courierAuthFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func GetOrderHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrderQueryRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewOrderLogic(r.Context(), svcCtx).GetOrder(&req, courierAuthFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListSkusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GamePathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewOrderLogic(r.Context(), svcCtx).ListSkus(req.GameId)
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func CreateProductHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateProductRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewProductLogic(r.Context(), svcCtx).Create(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func SetProductEnabledHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SetProductEnabledRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewProductLogic(r.Context(), svcCtx).SetEnabled(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListProductsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GamePathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewProductLogic(r.Context(), svcCtx).ListByGame(req.GameId, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// SyncSkusHandler GP-202 deploy-surface SKU registration: registers /
// re-prices the game's product price table into teller via the Courier admin
// surface AdminSku (partial failures leave per-item traces).
func SyncSkusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GamePathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewSkuSyncLogic(r.Context(), svcCtx).SyncGame(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// CallbackHandler channel S2S callback: native signature verification seam
// (sandbox HMAC / real placeholder). Verification before parsing; missing or
// mismatched signatures always 403 (payment.md security boundary 2).
func CallbackHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Parse path variables only: httpx.Parse pre-reads and consumes r.Body
		// when Content-Type is application/json, leaving the raw bytes for
		// signature verification empty → real channel callbacks (with JSON
		// content type) would always 403 with "invalid callback signature".
		var req types.ChannelPathRequest
		if err := httpx.ParsePath(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		signature, meta := channelNativeSignature(r)
		if signature == "" && req.Channel != channel.AlipayName {
			// Alipay async notification signatures come from the form field sign
			// (the adapter parses rawBody); other channels must carry a
			// signature header (sandbox X-Payment-Signature / WeChat
			// Wechatpay-Signature).
			httpx.ErrorCtx(r.Context(), w, logic.NewAPIError(http.StatusForbidden, "callback signature missing"))
			return
		}
		if err := logic.NewCallbackLogic(r.Context(), svcCtx).Handle(req.Channel, rawBody, signature, meta); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, struct{}{})
	}
}

// channelNativeSignature extracts the channel's native signature and
// verification metadata (GP-202). WeChat v3 uses the
// Wechatpay-Signature/-Timestamp/-Nonce/-Serial headers (the adapter needs
// platform-serial to select the platform certificate); the Alipay signature
// is a form field (the adapter parses the body, so this returns an empty
// signature and the caller lets it through per channel); other channels use
// the X-Payment-* headers.
func channelNativeSignature(r *http.Request) (string, map[string]string) {
	meta := map[string]string{
		"timestamp": r.Header.Get("X-Payment-Timestamp"),
		"nonce":     r.Header.Get("X-Payment-Nonce"),
	}
	if wechatSig := r.Header.Get("Wechatpay-Signature"); wechatSig != "" {
		meta["platform-serial"] = r.Header.Get("Wechatpay-Serial")
		if ts := r.Header.Get("Wechatpay-Timestamp"); ts != "" {
			meta["timestamp"] = ts
		}
		if n := r.Header.Get("Wechatpay-Nonce"); n != "" {
			meta["nonce"] = n
		}
		return wechatSig, meta
	}
	return r.Header.Get("X-Payment-Signature"), meta
}

// DispatchHandler delivery dispatch webhook (GP-203): verification before body
// parsing, missing/mismatched signatures always 403; dispatch failures return
// 502 (the teller Deliver hook stops the order at PAID accordingly).
func DispatchHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		if err := logic.NewDeliveryLogic(r.Context(), svcCtx).Dispatch(rawBody, r.Header.Get("X-Delivery-Signature")); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, struct{}{})
	}
}

// InternalGetOrderHandler S2S order fact lookup (GP-307): courier-adapter
// after-sales tickets validate orderId ownership (game_id/account_id).
// X-Internal-Token is strictly compared before parsing; when unset it is
// always 403 (fail-closed); the 404 leaks no more detail (whether the order
// does not exist or is not the caller's is judged by the caller on the same
// footing).
func InternalGetOrderHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Internal-Token")
		if svcCtx.Config.Internal.Token == "" || token != svcCtx.Config.Internal.Token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"internal order query disabled"}`))
			return
		}
		var req types.OrderPathRequest
		if err := httpx.ParsePath(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		order, err := svcCtx.ProjectionDB.Get(req.OrderId)
		if errors.Is(err, model.ErrOrderProjectionNotFound) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"order not found"}`))
			return
		}
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, logic.NewAPIError(http.StatusInternalServerError, "order query failed"))
			return
		}
		httpx.OkJsonCtx(r.Context(), w, map[string]any{"order": order})
	}
}

func SetDeliveryEndpointHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SetDeliveryEndpointRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewDeliveryLogic(r.Context(), svcCtx).ConfigureEndpoint(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func GetDeliveryEndpointHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeliveryEndpointPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewDeliveryLogic(r.Context(), svcCtx).GetEndpoint(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListDeliveriesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeliveryListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewDeliveryLogic(r.Context(), svcCtx).ListDeliveries(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func RedeliverHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeliveryOrderPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		if err := logic.NewDeliveryLogic(r.Context(), svcCtx).Redeliver(&req, authHeaderFrom(r)); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, struct{}{})
	}
}

func BackfillTargetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.BackfillTargetRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		if err := logic.NewDeliveryLogic(r.Context(), svcCtx).BackfillTarget(&req, authHeaderFrom(r)); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, struct{}{})
	}
}

func ListMyOrdersHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrderListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewOrderLogic(r.Context(), svcCtx).ListMyOrders(req.GameId, req.Env, courierAuthFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func AdminListOrdersHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AdminOrderQueryRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminOrderLogic(r.Context(), svcCtx).ListOrders(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func AdminGetOrderHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrderPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminOrderLogic(r.Context(), svcCtx).GetOrder(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func CreateRefundHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateRefundRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminOrderLogic(r.Context(), svcCtx).CreateRefund(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// CourierRedeliverHandler GP-204 broken-order reconciliation redelivery admin
// adapter (executed synchronously by the Courier admin surface).
func CourierRedeliverHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrderPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminOrderLogic(r.Context(), svcCtx).CourierRedeliver(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListRefundsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RefundListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminOrderLogic(r.Context(), svcCtx).ListRefunds(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListAuditHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AuditListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewAdminOrderLogic(r.Context(), svcCtx).ListAudit(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func GenerateStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GenerateStatementRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).Generate(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ListStatementsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).List(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func GetStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).Get(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func UpdateSettlementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateSettlementRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).UpdateSettlement(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

func ConfirmStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).Confirm(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// ExportStatementHandler exports statement CSV (text/csv download; a
// content-type response, not JSON).
func ExportStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		filename, data, err := logic.NewStatementLogic(r.Context(), svcCtx).Export(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// ResolveDisputeHandler operations review handling of partner disputes (GP-404
// settlement difference resolution).
func ResolveDisputeHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).ResolveDispute(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// DisputeRoundsHandler dispute round timeline (admin surface, GP-404 versioned
// audit trail).
func DisputeRoundsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewStatementLogic(r.Context(), svcCtx).DisputeRounds(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// ---- GP-404 partner self-service billing surface (role partner + partner_id
// row-level isolation) ----

// PartnerListStatementsHandler partner statement list (own statements).
func PartnerListStatementsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PartnerStatementListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewPartnerStatementLogic(r.Context(), svcCtx).List(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// PartnerGetStatementHandler partner statement detail.
func PartnerGetStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewPartnerStatementLogic(r.Context(), svcCtx).Get(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// PartnerExportStatementHandler partner statement CSV export (scope same as
// the detail view).
func PartnerExportStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		filename, data, err := logic.NewPartnerStatementLogic(r.Context(), svcCtx).Export(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// PartnerConfirmStatementHandler partner statement confirmation (confirm
// first, never auto-payment).
func PartnerConfirmStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementPathRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewPartnerStatementLogic(r.Context(), svcCtx).Confirm(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// PartnerDisputeStatementHandler partner files a dispute over a settlement
// difference.
func PartnerDisputeStatementHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DisputeStatementRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewPartnerStatementLogic(r.Context(), svcCtx).Dispute(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// PartnerStatementDifferencesHandler partner settlement difference list
// (diff != 0).
func PartnerStatementDifferencesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.StatementListRequest
		if err := httpx.Parse(r, &req); err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		resp, err := logic.NewPartnerStatementLogic(r.Context(), svcCtx).Differences(&req, authHeaderFrom(r))
		if err != nil {
			httpx.ErrorCtx(r.Context(), w, err)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
