package courier

// Read-only client for the Courier payment gateway (contract Frozen payment
// v1.1, see docs/zh/contract/payment.md): scope travels only via the
// X-Courier-Game-Id / X-Courier-Env request headers, never in URL/payload;
// the player token is passed through, ownership checks live on the Courier
// side (404 when not the owner).
//
// This service does not copy the order state machine: the source of truth for
// orders/amounts is Courier (teller); this client only does delivery
// forwarding + amount/currency/merchant ownership verification + a callback
// signature-verification seam.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// APIError Courier error (expanded from the {error:{code,message}} envelope).
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("courier %s: %s", e.Code, e.Message)
}

// IsCode reports whether the error carries the given contract error code
// (e.g. PAYMENT_SKU_NOT_FOUND).
func (e *APIError) IsCode(code string) bool {
	return e.Code == code
}

// Order order snapshot (payment.md v1.1 data model; read-only projection, no
// copied state machine).
type Order struct {
	Id          string `json:"id"`
	Status      string `json:"status"` // CREATED/PAID/DELIVERED/CLOSED
	SkuId       string `json:"skuId"`
	ProductId   string `json:"productId"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
	PayToken    string `json:"payToken"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	PaidAt      string `json:"paidAt"`
	DeliveredAt string `json:"deliveredAt"`
}

// Sku purchasable SKU list item (price-table projection).
type Sku struct {
	Id          string `json:"id"`
	ProductId   string `json:"productId"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
}

// Client HTTP client for the Courier payment gateway.
type Client struct {
	baseURL string
	http    *http.Client
}

func NewClient(baseURL string, timeout time.Duration) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: timeout},
	}
}

type envelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// ListSkus GET /v1/payments/skus (bearer passed through, scope in headers only).
func (c *Client) ListSkus(gameID, env, bearer string) ([]Sku, error) {
	var out []Sku
	if err := c.call(http.MethodGet, c.baseURL+"/v1/payments/skus", gameID, env, bearer, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateOrder POST /v1/payments/orders (request body is {skuId} only; the
// server sets the price).
func (c *Client) CreateOrder(gameID, env, bearer, skuID string) (*Order, error) {
	var out Order
	body := map[string]string{"skuId": skuID}
	if err := c.call(http.MethodPost, c.baseURL+"/v1/payments/orders", gameID, env, bearer, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetOrder GET /v1/payments/orders/{orderId}.
func (c *Client) GetOrder(gameID, env, bearer, orderID string) (*Order, error) {
	var out Order
	if err := c.call(http.MethodGet, c.baseURL+"/v1/payments/orders/"+url.PathEscape(orderID), gameID, env, bearer, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListOrders GET /v1/payments/orders (own orders, updatedAt descending; the
// contract has no pagination query params, response is {items, nextCursor}).
func (c *Client) ListOrders(gameID, env, bearer string) ([]Order, error) {
	var page struct {
		Items      []Order `json:"items"`
		NextCursor string  `json:"nextCursor"`
	}
	if err := c.call(http.MethodGet, c.baseURL+"/v1/payments/orders", gameID, env, bearer, nil, &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// ForwardCallback POST /v1/payments/callback (S2S, no bearer): forwards the
// channel callback raw body with X-Payment-Signature (HMAC-SHA256 hex).
// Signature verification is done by this service first (native channel
// signature); this call builds the HMAC Courier expects.
//
// gatewayID/gatewayEnv is the Courier scope the order belongs to (resolved
// from the mapping): the gateway scope middleware runs before auth and
// requires X-Courier-Game-Id / X-Courier-Env on all /v1/payments/* including
// callback, missing means COMMON_INVALID_ARGUMENT. Both must be non-empty
// (the caller provides them after resolving the order projection; empty is
// rejected at this layer to prevent silently falling back to a forward that
// is guaranteed to 400).
func (c *Client) ForwardCallback(rawBody []byte, hmacHex, gatewayID, gatewayEnv string) error {
	if gatewayID == "" || gatewayEnv == "" {
		return errors.New("courier callback forward missing scope (X-Courier-Game-Id/Env)")
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+"/v1/payments/callback", bytes.NewReader(rawBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Payment-Signature", hmacHex)
	req.Header.Set("X-Courier-Game-Id", gatewayID)
	req.Header.Set("X-Courier-Env", gatewayEnv)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var env2 envelope
	if err := json.Unmarshal(raw, &env2); err != nil {
		return fmt.Errorf("courier response is not an envelope: %w", err)
	}
	if env2.Error != nil {
		return &APIError{HTTPStatus: resp.StatusCode, Code: env2.Error.Code, Message: env2.Error.Message}
	}
	if resp.StatusCode >= 300 {
		return &APIError{HTTPStatus: resp.StatusCode, Code: "HTTP_" + http.StatusText(resp.StatusCode), Message: string(raw)}
	}
	return nil
}

// ---- Admin plane (Courier payment v1.2, /v1/payments/admin/*, S2S ops face) ----
//
// Admin endpoint auth = Authorization: Bearer <AdminToken> (empty token is
// fail-closed 401; the gateway never leaves it unprotected when unconfigured);
// the endpoints themselves are not on player bearer-scope routes, but the
// gateway global scope middleware still enforces the two headers before
// business validation (missing means 400), so the method signatures keep
// gameID/env like the player face — the caller resolves the courier scope from
// the game the order/product belongs to and passes it in.
// Admin credentials and player tokens are never mixed: adminToken is separate
// from the bearer.

// AdminSkuReq admin-plane SKU registration/price-update request (v1.2 admin
// endpoints; the server is the pricing source of truth).
// GameID/Env (contract v1.3 SKU scope isolation) makes registration
// scope-isolated: a SKU with a gameId is visible/purchasable only within its
// scope; other scopes treat it as nonexistent; empty = global. The older
// gateway ignores unknown fields as defaults, behavior unchanged.
type AdminSkuReq struct {
	SkuId       string `json:"skuId"`
	ProductId   string `json:"productId"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
	GameID      string `json:"gameId,omitempty"`
	Env         string `json:"env,omitempty"`
}

// AdminOrder admin-plane order view (v1.2; payToken never sent down; includes
// the stuck-order PAID marker and refund registration facts).
type AdminOrder struct {
	Id          string           `json:"id"`
	Status      string           `json:"status"`
	AccountId   string           `json:"accountId"`
	GameId      string           `json:"gameId"`
	SkuId       string           `json:"skuId"`
	ProductId   string           `json:"productId"`
	Form        string           `json:"form"`
	AmountCents int64            `json:"amountCents"`
	Currency    string           `json:"currency"`
	CreatedAt   string           `json:"createdAt"`
	UpdatedAt   string           `json:"updatedAt"`
	PaidAt      string           `json:"paidAt,omitempty"`
	DeliveredAt string           `json:"deliveredAt,omitempty"`
	Refunds     []AdminRefundEnt `json:"refunds,omitempty"`
}

// AdminOrderPage admin-plane global search pagination (cursor keyset =
// updatedAt+orderID base64).
type AdminOrderPage struct {
	Items      []AdminOrder `json:"items"`
	NextCursor string       `json:"nextCursor"`
}

// AdminRefundEnt refund registration fact entry (v1.2 admin plane).
type AdminRefundEnt struct {
	Action      string `json:"action"`
	AmountCents int64  `json:"amountCents"`
	Reason      string `json:"reason"`
	At          string `json:"at"`
}

// AdminRefund admin-plane refund registration result (idempotent: registering
// the same order+action again returns the existing entry).
type AdminRefund struct {
	OrderId string         `json:"orderId"`
	Refund  AdminRefundEnt `json:"refund"`
}

// AdminRedeliver admin-plane reconciliation redelivery result for a stuck
// order (stuck at PAID).
type AdminRedeliver struct {
	Order       AdminOrder `json:"order"`
	Redelivered bool       `json:"redelivered"`
}

// AdminOrderQuery admin-plane search filters (gameId/status/accountId +
// bounded pagination).
type AdminOrderQuery struct {
	GameId    string
	Status    string
	AccountId string
	Limit     int
	Cursor    string
}

// adminBearer wraps the admin credential (Authorization: Bearer <token>);
// empty token = no Authorization header, the gateway's fail-closed 401
// COMMON_UNAUTHENTICATED is surfaced as-is (APIError) so the caller can tell
// the admin plane is not wired up.
func adminBearer(token string) string {
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

// AdminSku POST /v1/payments/admin/skus (register/price-update a SKU;
// re-registering = price update, existing orders are unaffected). The server
// is the pricing source of truth; integrators register per game ownership.
func (c *Client) AdminSku(gameID, env, adminToken string, req *AdminSkuReq) (*Sku, error) {
	var out struct {
		Sku Sku `json:"sku"`
	}
	if err := c.call(http.MethodPost, c.baseURL+"/v1/payments/admin/skus", gameID, env, adminBearer(adminToken), req, &out); err != nil {
		return nil, err
	}
	return &out.Sku, nil
}

// AdminListOrders GET /v1/payments/admin/orders (global search + bounded
// pagination).
func (c *Client) AdminListOrders(gameID, env, adminToken string, q AdminOrderQuery) (*AdminOrderPage, error) {
	u, err := url.Parse(c.baseURL + "/v1/payments/admin/orders")
	if err != nil {
		return nil, err
	}
	qs := u.Query()
	if q.GameId != "" {
		qs.Set("gameId", q.GameId)
	}
	if q.Status != "" {
		qs.Set("status", q.Status)
	}
	if q.AccountId != "" {
		qs.Set("accountId", q.AccountId)
	}
	if q.Limit > 0 {
		qs.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Cursor != "" {
		qs.Set("cursor", q.Cursor)
	}
	u.RawQuery = qs.Encode()
	var out AdminOrderPage
	if err := c.call(http.MethodGet, u.String(), gameID, env, adminBearer(adminToken), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AdminGetOrder GET /v1/payments/admin/orders/{orderId} (admin detail, no
// payToken).
func (c *Client) AdminGetOrder(gameID, env, adminToken, orderID string) (*AdminOrder, error) {
	var out AdminOrder
	if err := c.call(http.MethodGet, c.baseURL+"/v1/payments/admin/orders/"+url.PathEscape(orderID), gameID, env, adminBearer(adminToken), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AdminRedeliver POST /v1/payments/admin/orders/{orderId}/redeliver
// (reconciliation redelivery for stuck orders): only orders stuck at PAID can
// be redelivered; DELIVERED/CLOSED gets 409 PAYMENT_ORDER_STATE.
func (c *Client) AdminRedeliver(gameID, env, adminToken, orderID string) (*AdminRedeliver, error) {
	var out AdminRedeliver
	if err := c.call(http.MethodPost, c.baseURL+"/v1/payments/admin/orders/"+url.PathEscape(orderID)+"/redeliver", gameID, env, adminBearer(adminToken), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AdminRefund POST /v1/payments/admin/orders/{orderId}/refund (refund/
// correction registration; action REFUND/CORRECTION). Amount must be ≤ what
// was paid (≤0 records the full amount, clamped gateway-side); idempotent:
// registering the same order+action again returns the existing entry.
func (c *Client) AdminRefund(gameID, env, adminToken, orderID, action string, amountCents int64, reason string) (*AdminRefund, error) {
	body := map[string]any{"action": action, "amountCents": amountCents}
	if reason != "" {
		body["reason"] = reason
	}
	var out AdminRefund
	if err := c.call(http.MethodPost, c.baseURL+"/v1/payments/admin/orders/"+url.PathEscape(orderID)+"/refund", gameID, env, adminBearer(adminToken), body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) call(method, urlStr, gameID, env, bearer string, reqBody any, out any) error {
	var body io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, urlStr, body)
	if err != nil {
		return err
	}
	// scope travels in headers only (scope.md transport section); the bearer is
	// passed through as-is (the caller supplies a full Authorization header,
	// e.g. "Bearer <token>")
	req.Header.Set("X-Courier-Game-Id", gameID)
	req.Header.Set("X-Courier-Env", env)
	if bearer != "" {
		req.Header.Set("Authorization", bearer)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var env2 envelope
	if err := json.Unmarshal(raw, &env2); err != nil {
		return fmt.Errorf("courier response is not an envelope: %w", err)
	}
	if env2.Error != nil {
		return &APIError{HTTPStatus: resp.StatusCode, Code: env2.Error.Code, Message: env2.Error.Message}
	}
	if resp.StatusCode >= 300 {
		return &APIError{HTTPStatus: resp.StatusCode, Code: "HTTP_" + http.StatusText(resp.StatusCode), Message: string(raw)}
	}
	if out != nil && len(env2.Data) > 0 {
		if err := json.Unmarshal(env2.Data, out); err != nil {
			return err
		}
	}
	return nil
}

// ErrUpstream wrapper marker for an unreachable upstream.
var ErrUpstream = errors.New("courier upstream error")
