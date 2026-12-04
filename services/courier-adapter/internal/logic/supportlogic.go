package logic

// GP-307 after-sales tickets (F25): reuse/adapt the Courier SupportProvider
// (croupier; contract Frozen v1.1, read-only). Spawn acts as the integrator:
//   - the ticket owner account = platform user ↔ Courier one-to-one binding
//     (same GP-201 binding/proxy-login);
//   - the context linking facts are built on the Spawn side: spawn_user_id /
//     courier_account_id / game_id are auto-attached and cannot be overridden
//     by business data (contract Client Requirements); serverId enters the
//     context only after its ownership is validated against the game-catalog
//     public game-server table; orderId is passed through only after its
//     ownership is validated against the payments S2S order facts (self +
//     this game) (the Courier contract treats context as an open set with zero
//     interpretation);
//   - the processing trail = the Courier ticket message stream (PLAYER/AGENT/
//     SYSTEM, detail ascending) + Spawn-side audit (create/append).
// The agent side (reply/close) goes through the Courier admin plane, not this
// service (contract boundary).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tappi/tappi/services/courier-adapter/courier"
	"github.com/tappi/tappi/services/courier-adapter/internal/svc"
	"github.com/tappi/tappi/services/courier-adapter/internal/types"
	"github.com/tappi/tappi/services/courier-adapter/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type SupportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSupportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SupportLogic {
	return &SupportLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// validContextKey validates the contract context key shape: 1-32 chars of [a-zA-Z0-9_.].
func validContextKey(k string) bool {
	if n := len(k); n < 1 || n > 32 {
		return false
	}
	for _, c := range k {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// mapping validates game integration + the ticket capability being enabled.
func (l *SupportLogic) mapping(spawnGameID string) (*model.GameMapping, error) {
	mapping, err := l.svcCtx.Mappings.Get(spawnGameID)
	if err != nil {
		if errors.Is(err, model.ErrMappingNotFound) {
			return nil, newAPIError(http.StatusNotFound, "game is not integrated with Courier")
		}
		return nil, newAPIError(http.StatusInternalServerError, "failed to query mapping")
	}
	if !mapping.Capabilities.Support {
		return nil, newAPIError(http.StatusForbidden, "support tickets are not enabled for this game")
	}
	return mapping, nil
}

// Create ticket creation: binding/proxy login → build the linking context →
// Courier ticket creation → audit.
func (l *SupportLogic) Create(req *types.CreateSupportTicketRequest, authHeader string, userID int64) (*types.SupportTicketResponse, error) {
	mapping, err := l.mapping(req.Id)
	if err != nil {
		return nil, err
	}
	sess, err := l.session(mapping, authHeader, userID)
	if err != nil {
		return nil, err
	}
	ctxMap, err := l.buildContext(mapping, sess.AccountID, req, userID)
	if err != nil {
		return nil, err
	}
	t, err := l.svcCtx.Courier.CreateTicket(l.ctx, mapping.CourierGameId, mapping.Env, sess.AccessToken, courier.SupportTicketInput{
		Title:    req.Title,
		Body:     req.Body,
		Category: req.Category,
		Context:  ctxMap,
	})
	if err != nil {
		l.Errorf("courier create ticket failed (user %d game %s): %v", userID, req.Id, err)
		return nil, supportUpstreamError(err)
	}
	l.audit(userID, "support_ticket_create", t.ID,
		fmt.Sprintf(`{"spawnGameId":%q,"category":%q,"contextKeys":%d}`, req.Id, req.Category, len(ctxMap)))
	return &types.SupportTicketResponse{Ticket: *t}, nil
}

// List my ticket list (updatedAt descending, limit/cursor passed through per the contract).
func (l *SupportLogic) List(req *types.SupportTicketListRequest, authHeader string, userID int64) (*types.SupportTicketListResponse, error) {
	mapping, err := l.mapping(req.Id)
	if err != nil {
		return nil, err
	}
	sess, err := l.session(mapping, authHeader, userID)
	if err != nil {
		return nil, err
	}
	page, err := l.svcCtx.Courier.ListTickets(l.ctx, mapping.CourierGameId, mapping.Env, sess.AccessToken, req.Limit, req.Cursor)
	if err != nil {
		l.Errorf("courier list tickets failed (user %d game %s): %v", userID, req.Id, err)
		return nil, supportUpstreamError(err)
	}
	return &types.SupportTicketListResponse{Items: page.Items, NextCursor: page.NextCursor}, nil
}

// Detail ticket detail: the processing trail = messages (createdAt ascending).
func (l *SupportLogic) Detail(req *types.SupportTicketPathRequest, authHeader string, userID int64) (*types.SupportTicketDetailResponse, error) {
	mapping, err := l.mapping(req.Id)
	if err != nil {
		return nil, err
	}
	sess, err := l.session(mapping, authHeader, userID)
	if err != nil {
		return nil, err
	}
	d, err := l.svcCtx.Courier.TicketDetail(l.ctx, mapping.CourierGameId, mapping.Env, sess.AccessToken, req.TicketId)
	if err != nil {
		l.Errorf("courier ticket detail failed (user %d ticket %s): %v", userID, req.TicketId, err)
		return nil, supportUpstreamError(err)
	}
	return &types.SupportTicketDetailResponse{Ticket: d.Ticket, Messages: d.Messages}, nil
}

// Append append a ticket message (CLOSED → 409 pass-through semantics; a player
// message does not change the status).
func (l *SupportLogic) Append(req *types.AppendSupportTicketRequest, authHeader string, userID int64) (*types.SupportMessageResponse, error) {
	mapping, err := l.mapping(req.Id)
	if err != nil {
		return nil, err
	}
	sess, err := l.session(mapping, authHeader, userID)
	if err != nil {
		return nil, err
	}
	m, err := l.svcCtx.Courier.AppendTicketMessage(l.ctx, mapping.CourierGameId, mapping.Env, sess.AccessToken, req.TicketId, req.Body)
	if err != nil {
		l.Errorf("courier append message failed (user %d ticket %s): %v", userID, req.TicketId, err)
		return nil, supportUpstreamError(err)
	}
	l.audit(userID, "support_ticket_append", req.TicketId, fmt.Sprintf(`{"spawnGameId":%q}`, req.Id))
	return &types.SupportMessageResponse{Message: *m}, nil
}

// FAQ search (empty keyword = full set; an empty result is the normal empty
// state, not an error).
func (l *SupportLogic) FAQ(req *types.SupportFaqRequest, authHeader string, userID int64) (*types.SupportFaqResponse, error) {
	mapping, err := l.mapping(req.Id)
	if err != nil {
		return nil, err
	}
	sess, err := l.session(mapping, authHeader, userID)
	if err != nil {
		return nil, err
	}
	items, err := l.svcCtx.Courier.SearchFAQ(l.ctx, mapping.CourierGameId, mapping.Env, sess.AccessToken, req.Keyword, req.Limit)
	if err != nil {
		l.Errorf("courier faq failed (user %d game %s): %v", userID, req.Id, err)
		return nil, supportUpstreamError(err)
	}
	return &types.SupportFaqResponse{Items: items}, nil
}

// session binding/proxy login (same GP-201 path).
func (l *SupportLogic) session(mapping *model.GameMapping, authHeader string, userID int64) (*courier.Session, error) {
	return NewSessionLogic(l.ctx, l.svcCtx).EnsureSession(mapping, authHeader, userID)
}

// buildContext linking-fact construction: the business context is laid down first
// (key/value shape precheck, anything over the limit is a 400); Spawn's
// auto-attached facts override the reserved keys (contract: auto-attached keys
// cannot be overridden by business); serverId is validated against the
// game-catalog game-server table (nonexistent or not belonging to this game →
// 400); orderId is validated against the payments order facts (nonexistent or
// not the self/this-game → 400); total ≤10 keys (contract cap).
func (l *SupportLogic) buildContext(mapping *model.GameMapping, courierAccountID string, req *types.CreateSupportTicketRequest, userID int64) (map[string]any, error) {
	ctxMap := map[string]any{}
	for k, v := range req.Context {
		if !validContextKey(k) {
			return nil, newAPIError(http.StatusBadRequest, "context keys must be 1-32 chars [a-zA-Z0-9_.]")
		}
		switch tv := v.(type) {
		case string:
			if utf8.RuneCountInString(tv) > 256 {
				return nil, newAPIError(http.StatusBadRequest, "context string values must be ≤256 chars")
			}
		case bool:
		case json.Number: // go-zero httpx.Parse decodes with UseNumber, so numbers land as json.Number
		case float64: // fallback (direct-construction cases)
		default:
			return nil, newAPIError(http.StatusBadRequest, "context values must be string/number/boolean")
		}
		ctxMap[k] = v
	}
	// Game-server ownership validation (game-catalog public game-server table; an
	// unreachable upstream fails open, writing no game-server fact)
	if sid := strings.TrimSpace(req.ServerId); sid != "" {
		serverName, err := l.catalogServer(mapping.SpawnGameId, sid)
		if err != nil {
			return nil, err
		}
		ctxMap["server_id"] = sid
		ctxMap["server_name"] = serverName
	}
	if oid := strings.TrimSpace(req.OrderId); oid != "" {
		if utf8.RuneCountInString(oid) > 64 {
			return nil, newAPIError(http.StatusBadRequest, "orderId too long")
		}
		if err := l.validateOrderOwnership(mapping, oid, userID); err != nil {
			return nil, err
		}
		ctxMap["order_id"] = oid
	}
	// Auto-attached facts (override the reserved keys; business cannot preempt them)
	ctxMap["spawn_user_id"] = userID
	ctxMap["courier_account_id"] = courierAccountID
	ctxMap["game_id"] = mapping.CourierGameId
	if len(ctxMap) > 10 {
		return nil, newAPIError(http.StatusBadRequest, "total context keys must be ≤10 (including auto-attached facts)")
	}
	return ctxMap, nil
}

// catalogServer looks up the game-catalog public game-server table to validate
// game-server ownership (returns the game-server name). An unreachable upstream
// or query failure fails open: no game-server fact is written and ticket
// creation is not blocked (the game-server check is an enhancement fact, not a
// hard prerequisite for creating a ticket); a game server that exists but does
// not match → 400.
func (l *SupportLogic) catalogServer(spawnGameID, serverID string) (string, error) {
	servers, err := fetchCatalogServers(l.ctx, l.svcCtx, spawnGameID)
	if err != nil {
		l.Errorf("list catalog servers for game %s failed: %v", spawnGameID, err)
		return "", nil
	}
	for _, s := range servers {
		if serverIDOf(s) == serverID {
			name, _ := s["name"].(string)
			return name, nil
		}
	}
	return "", newAPIError(http.StatusBadRequest, "server not found or not belonging to this game")
}

// serverIDOf normalize a game-server id (JSON number float64 / string-tolerant).
func serverIDOf(s map[string]any) string {
	switch v := s["id"].(type) {
	case float64:
		return fmt.Sprintf("%d", int64(v))
	case string:
		return v
	}
	return ""
}

// validateOrderOwnership GP-307 strict order ownership check: verify via the
// payments S2S order facts (GET /internal/orders/:orderId, X-Internal-Token)
// that orderId belongs to the current platform user and this game (previously
// only a hygiene check with pass-through, so a user could submit any order_id).
// The check is an enhancement fact: an unconfigured BaseURL/token, an
// unreachable upstream, or a rejection (including 403 for an unset token)
// fails open and keeps the hygiene pass-through (same as the game-server
// check, not blocking ticket creation); an order that clearly does not exist
// or does not belong to self/this game → 400 (the same policy for 404 and an
// ownership mismatch, not leaking existence).
func (l *SupportLogic) validateOrderOwnership(mapping *model.GameMapping, orderID string, userID int64) error {
	pc := paymentsClient(l.svcCtx)
	if pc.base == "" || pc.token == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(l.ctx, http.MethodGet,
		pc.base+"/internal/orders/"+url.PathEscape(orderID), nil)
	if err != nil {
		l.Errorf("build payments order query %s failed: %v", orderID, err)
		return nil
	}
	req.Header.Set("X-Internal-Token", pc.token)
	resp, err := pc.hc.Do(req)
	if err != nil {
		l.Errorf("payments order query %s failed: %v", orderID, err)
		return nil
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return newAPIError(http.StatusBadRequest, "order not found or not belonging to the current user")
	default:
		l.Errorf("payments order query %s status %d, skip ownership validation", orderID, resp.StatusCode)
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		l.Errorf("read payments order %s failed: %v", orderID, err)
		return nil
	}
	var body struct {
		Order struct {
			GameId    string `json:"game_id"`
			AccountId string `json:"account_id"`
		} `json:"order"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		l.Errorf("decode payments order %s failed: %v", orderID, err)
		return nil
	}
	if body.Order.GameId != mapping.SpawnGameId || body.Order.AccountId != strconv.FormatInt(userID, 10) {
		return newAPIError(http.StatusBadRequest, "order not found or not belonging to the current user")
	}
	return nil
}

// fetchCatalogServers GET {game-catalog}/games/:id/servers (public read).
func fetchCatalogServers(ctx context.Context, svcCtx *svc.ServiceContext, spawnGameID string) ([]map[string]any, error) {
	pc := catalogClient(svcCtx)
	url := pc.base + "/games/" + spawnGameID + "/servers"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := pc.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("game-catalog unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("game-catalog servers status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	return body.Items, nil
}

// supportUpstreamError support-domain error mapping: pass through the
// semantics of contract domain error codes, everything else becomes 502.
func supportUpstreamError(err error) error {
	var apiErr *courier.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case "SUPPORT_TICKET_NOT_FOUND":
			return newAPIError(http.StatusNotFound, "ticket not found")
		case "SUPPORT_TICKET_CLOSED":
			return newAPIError(http.StatusConflict, "ticket is closed, cannot append a message")
		case "COMMON_INVALID_ARGUMENT":
			return newAPIError(http.StatusBadRequest, "invalid ticket arguments (title 1-120 chars / body 1-4000 chars)")
		case "RATE_LIMITED":
			return newAPIError(http.StatusTooManyRequests, "ticket creation too frequent, please try again later")
		}
	}
	return courierUpstreamError("courier support service unavailable", err)
}

// audit records ticket-action audit (processing trail; a failure is logged
// only and does not block the main flow).
func (l *SupportLogic) audit(userID int64, action, resourceID, detail string) {
	if err := l.svcCtx.Audits.Insert(userID, action, "support_ticket", resourceID, detail, clientIP(l.ctx)); err != nil {
		l.Errorf("audit %s failed: %v", action, err)
	}
}
