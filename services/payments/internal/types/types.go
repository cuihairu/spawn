package types

// GP-202 request/response types.

// Product product config view (server-side price + merchant ownership).
type Product struct {
	Id          string `json:"id"`
	ProductId   string `json:"product_id"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amount_cents"`
	// BaseQuantity base purchase content quantity (the base amount for GP-202
	// multiplier gifting)
	BaseQuantity int64  `json:"base_quantity"`
	Currency     string `json:"currency"`
	GameId       string `json:"game_id"`
	PartnerId    int64  `json:"partner_id"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// Order order snapshot (Courier read-only projection; does not copy the state
// machine).
type Order struct {
	Id          string `json:"id"`
	Status      string `json:"status"`
	SkuId       string `json:"sku_id"`
	ProductId   string `json:"product_id"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
	PayToken    string `json:"pay_token"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	PaidAt      string `json:"paid_at"`
	DeliveredAt string `json:"delivered_at"`
}

// CreateProductRequest create a product (path id = SKU identifier).
type CreateProductRequest struct {
	Id          string `path:"id"`
	ProductId   string `json:"product_id"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amount_cents"`
	// BaseQuantity base purchase content quantity (optional; default 0 = no
	// numeric content for the product)
	BaseQuantity int64  `json:"base_quantity,optional"`
	Currency     string `json:"currency"`
	GameId       string `json:"game_id"`
	PartnerId    int64  `json:"partner_id,optional"`
}

// SetProductEnabledRequest list/delist a product (path id = SKU identifier).
type SetProductEnabledRequest struct {
	Id      string `path:"id"`
	Enabled bool   `json:"enabled"`
}

// ProductPathRequest path id = SKU identifier.
type ProductPathRequest struct {
	Id string `path:"id"`
}

type ProductListResponse struct {
	Items []Product `json:"items"`
}

// SkuSyncItem single SKU registration result (partial failures leave per-item
// traces; only the error code is reported, internal details are not leaked).
type SkuSyncItem struct {
	SkuId  string `json:"skuId"`
	Synced bool   `json:"synced"`
	Error  string `json:"error,omitempty"`
}

// SkuSyncResponse deploy-surface SKU registration result (GP-202): the full
// payment_products set is registered / re-priced into teller via the Courier
// admin surface AdminSku; partial failures do not affect the rest.
type SkuSyncResponse struct {
	GameId string        `json:"gameId"`
	Items  []SkuSyncItem `json:"items"`
	Synced int64         `json:"synced"`
	Failed int64         `json:"failed"`
}

// CreateOrderRequest player places an order: scope = path gameId; the request
// body carries only skuId + optional coupon_ids (server-side pricing and
// coupon quotes, payment.md security boundary 1—the client never sends trusted
// amounts); env defaults to prod. server_id/role_id are the recharge target
// (GP-201 server/role catalog; the server validates ownership and open state).
// coupon_ids are claimed coupon ids (GP-305): the server quotes per coupon
// (threshold/discount/stackability) and amounts are always computed on this
// side.
type CreateOrderRequest struct {
	GameId    string  `path:"gameId"`
	SkuId     string  `json:"sku_id"`
	CouponIds []int64 `json:"coupon_ids,optional"`
	ServerId  int64   `json:"server_id,optional"`
	RoleId    string  `json:"role_id,optional"`
	Env       string  `json:"env,optional"`
}

// OrderQueryRequest player order query: scope = path gameId.
type OrderQueryRequest struct {
	GameId  string `path:"gameId"`
	OrderId string `path:"orderId"`
	Env     string `json:"env,optional"`
}

// OrderListRequest player my-orders list: scope = path gameId (no orderId).
type OrderListRequest struct {
	GameId string `path:"gameId"`
	Env    string `json:"env,optional"`
}

// OrderResponse order snapshot (Courier read-only projection + ownership
// verification passed through verbatim). DiscountCents/PayAmountCents are the
// GP-305 server-side coupon quotes (discount and payable amount, informational;
// Courier still collects the list price, and the discount is this side's
// concession ledger).
type OrderResponse struct {
	Order          Order           `json:"order"`
	DiscountCents  int64           `json:"discount_cents,omitempty"`
	PayAmountCents int64           `json:"pay_amount_cents,omitempty"`
	Coupons        []CouponApplied `json:"coupons,omitempty"`
}

// CouponApplied coupons actually applied to the order (quote snapshot).
type CouponApplied struct {
	CouponId      int64  `json:"coupon_id"`
	Code          string `json:"code"`
	DiscountCents int64  `json:"discount_cents"`
}

// CallbackRequest channel callback: S2S, signature via X-Payment-Signature
// (native channel signature seam).
type CallbackRequest struct {
	OrderId string `json:"orderId"`
	PaidAt  string `json:"paidAt"`
}

// GamePathRequest path gameId (scope carrier).
type GamePathRequest struct {
	GameId string `path:"gameId"`
}

// ChannelPathRequest path channel (channel adapter name: sandbox / real).
type ChannelPathRequest struct {
	Channel string `path:"channel"`
}

// SetDeliveryEndpointRequest configures the game-server delivery endpoint
// (GP-203; admin surface). secret is the HMAC key this service signs
// game-server delivery requests with (X-Game-Delivery-Signature).
type SetDeliveryEndpointRequest struct {
	GameId   string `path:"gameId"`
	Endpoint string `json:"endpoint"`
	Secret   string `json:"secret"`
	Enabled  *bool  `json:"enabled,optional"`
}

// DeliveryEndpointPathRequest path gameId.
type DeliveryEndpointPathRequest struct {
	GameId string `path:"gameId"`
}

// DeliveryEndpointView delivery endpoint config view (the key only reports
// whether it is set, never the plaintext).
type DeliveryEndpointView struct {
	GameId    string `json:"game_id"`
	Endpoint  string `json:"endpoint"`
	SecretSet bool   `json:"secret_set"`
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at"`
}

type DeliveryEndpointResponse struct {
	Endpoint DeliveryEndpointView `json:"endpoint"`
}

// DeliveryListRequest admin delivery list filter (query optional).
type DeliveryListRequest struct {
	GameId string `form:"game_id,optional"`
	Status string `form:"status,optional"`
}

// DeliveryOrderPathRequest path orderId (delivery ledger key).
type DeliveryOrderPathRequest struct {
	OrderId string `path:"orderId"`
}

// BackfillTargetRequest backfill target value for an order (server/role).
type BackfillTargetRequest struct {
	OrderId  string `path:"orderId"`
	ServerId int64  `json:"server_id"`
	RoleId   string `json:"role_id,optional"`
}

// DeliveryOrderView delivery ledger view (delivery execution facts, not an
// order state machine).
type DeliveryOrderView struct {
	OrderId     string `json:"order_id"`
	GameId      string `json:"game_id"`
	ServerId    int64  `json:"server_id"`
	RoleId      string `json:"role_id"`
	AccountId   string `json:"account_id"`
	SkuId       string `json:"sku_id"`
	ProductId   string `json:"product_id"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"last_error"`
	NextRetryAt string `json:"next_retry_at"`
	DeliveredAt string `json:"delivered_at"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type DeliveryListResponse struct {
	Items []DeliveryOrderView `json:"items"`
}

// OrderListResponse player my-orders list (Courier read-only projection,
// updatedAt descending).
type OrderListResponse struct {
	Items      []Order `json:"items"`
	NextCursor string  `json:"next_cursor"`
}

// AdminOrderQueryRequest operations order lookup (projection fact copy; filters
// optional).
type AdminOrderQueryRequest struct {
	GameId    string `form:"game_id,optional"`
	Status    string `form:"status,optional"`
	AccountId string `form:"account_id,optional"`
	Limit     int64  `form:"limit,optional"`
	Offset    int64  `form:"offset,optional"`
}

// OrderProjectionView order fact copy view (state = value reported by
// Courier).
type OrderProjectionView struct {
	OrderId     string `json:"order_id"`
	GameId      string `json:"game_id"`
	PartnerId   int64  `json:"partner_id"`
	AccountId   string `json:"account_id"`
	SkuId       string `json:"sku_id"`
	ProductId   string `json:"product_id"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amount_cents"`
	// BaseQuantity base purchase quantity (fixed from the server-side product
	// config at order time)
	BaseQuantity int64  `json:"base_quantity"`
	Currency     string `json:"currency"`
	Status       string `json:"status"`
	PaidAt       string `json:"paid_at"`
	DeliveredAt  string `json:"delivered_at"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type AdminOrderListResponse struct {
	Items []OrderProjectionView `json:"items"`
}

// OrderPathRequest path orderId (projection/refund operation key).
type OrderPathRequest struct {
	OrderId string `path:"orderId"`
}

// CreateRefundRequest refund/reversal intent registration (admin adapter;
// amount defaults to the order's full amount).
type CreateRefundRequest struct {
	OrderId     string `path:"orderId"`
	Action      string `json:"action,optional"` // REFUND (default) / CORRECTION
	AmountCents int64  `json:"amount_cents,optional"`
	Reason      string `json:"reason"`
}

type RefundView struct {
	Id          int64  `json:"id"`
	OrderId     string `json:"order_id"`
	Action      string `json:"action"`
	AmountCents int64  `json:"amount_cents"`
	Reason      string `json:"reason"`
	Status      string `json:"status"`
	Note        string `json:"note"`
	CreatedBy   int64  `json:"created_by"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type RefundResponse struct {
	Refund RefundView `json:"refund"`
	// Execution refund execution state (GP-204 executor): pending = unwired or
	// transient failure, retries stay PENDING; executed = Courier admin surface
	// accepted the registration; rejected = Courier deterministically refused.
	// Never fakes execution success—unwired/failed stays pending, never reports
	// executed.
	Execution string `json:"execution"`
}

type RefundListResponse struct {
	Items []RefundView `json:"items"`
}

// CourierRedeliverResponse broken-order reconciliation redelivery result
// (GP-204 admin adapter, executed synchronously by the Courier admin surface):
// redelivered reports truthfully—when Courier stops at PAID (paid but not
// delivered) it re-delivers the Deliver hook and sets DELIVERED, otherwise it
// stays PAID with no second delivery; courier_status is a snapshot of the
// Courier-side order state (the projection may lag; Courier is authoritative).
type CourierRedeliverResponse struct {
	Redelivered   bool   `json:"redelivered"`
	CourierStatus string `json:"courier_status"`
}

// RefundListRequest refund intent list (status optional filter).
type RefundListRequest struct {
	Status string `form:"status,optional"`
}

// AuditListRequest audit list (orderId optional filter).
type AuditListRequest struct {
	OrderId string `form:"order_id,optional"`
}

type AuditView struct {
	Id        int64  `json:"id"`
	OrderId   string `json:"order_id"`
	ActorId   int64  `json:"actor_id"`
	ActorRole string `json:"actor_role"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	Ip        string `json:"ip"`
	CreatedAt string `json:"created_at"`
}

type AuditListResponse struct {
	Items []AuditView `json:"items"`
}

// ---- GP-205 vendor statements ----

// GenerateStatementRequest generate a statement (one vendor + one merchant +
// one period; split_rate_bp is the contract split-rate basis points, e.g.
// 7000 = 70%).
type GenerateStatementRequest struct {
	Vendor      string `json:"vendor"`
	PartnerId   int64  `json:"partner_id"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	SplitRateBp int64  `json:"split_rate_bp"`
}

type StatementPathRequest struct {
	Id int64 `path:"id"`
}

type StatementListRequest struct {
	Vendor    string `form:"vendor,optional"`
	PartnerId int64  `form:"partner_id,optional"`
	Status    string `form:"status,optional"`
}

type UpdateSettlementRequest struct {
	Id         int64 `path:"id"`
	Settlement int64 `json:"settlement"`
}

// StatementView statement snapshot (paid total / concession / refund offset /
// split base and amount / difference).
type StatementView struct {
	Id            int64  `json:"id"`
	Vendor        string `json:"vendor"`
	PartnerId     int64  `json:"partner_id"`
	PeriodStart   string `json:"period_start"`
	PeriodEnd     string `json:"period_end"`
	PaidTotal     int64  `json:"paid_total"`
	DiscountTotal int64  `json:"discount_total"`
	RefundTotal   int64  `json:"refund_total"`
	SplitBase     int64  `json:"split_base"`
	SplitRateBp   int64  `json:"split_rate_bp"`
	SplitAmount   int64  `json:"split_amount"`
	Settlement    int64  `json:"settlement"`
	Diff          int64  `json:"diff"`
	OrderCount    int    `json:"order_count"`
	Status        string `json:"status"`
	ConfirmedBy   int64  `json:"confirmed_by"`
	ConfirmedAt   string `json:"confirmed_at"`
	// DisputeBy/DisputeAt/DisputeReason settlement difference dispute (GP-404):
	// non-zero/non-empty means the partner filed a dispute over this period's
	// difference, awaiting operations review.
	DisputeBy     int64  `json:"dispute_by"`
	DisputeAt     string `json:"dispute_at"`
	DisputeReason string `json:"dispute_reason"`
	CreatedBy     int64  `json:"created_by"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type StatementResponse struct {
	Statement StatementView `json:"statement"`
}

type StatementListResponse struct {
	Items []StatementView `json:"items"`
}

// StatementDisputeRoundView dispute round trail (GP-404 versioned timeline):
// the main table's dispute_reason is overwriting and keeps only the latest
// round; this view traces back every dispute and reviewer per round.
type StatementDisputeRoundView struct {
	Id            int64  `json:"id"`
	StatementId   int64  `json:"statement_id"`
	Round         int    `json:"round"`
	DisputeBy     int64  `json:"dispute_by"`
	DisputeAt     string `json:"dispute_at"`
	DisputeReason string `json:"dispute_reason"`
	DiffAtDispute int64  `json:"diff_at_dispute"`
	ResolvedBy    int64  `json:"resolved_by"`
	ResolvedAt    string `json:"resolved_at"`
}

// StatementDisputeRoundsResponse dispute round timeline (admin query).
type StatementDisputeRoundsResponse struct {
	StatementId int64                       `json:"statement_id"`
	Status      string                      `json:"status"`
	Items       []StatementDisputeRoundView `json:"items"`
}

// ---- GP-404 partner self-service statement confirmation / settlement
// differences ----

// DisputeStatementRequest partner files a dispute over a difference (dispute
// reason required, audited).
type DisputeStatementRequest struct {
	Id     int64  `path:"id"`
	Reason string `json:"reason"`
}

// PartnerStatementListRequest partner self-service statement list (read-only,
// own statements only).
type PartnerStatementListRequest struct {
	Vendor string `form:"vendor,optional"`
	Status string `form:"status,optional"`
}

// ---- GP-305 coupons ----

// CouponConfig coupon definition (server-side config domain).
// discount_type=fixed (discount_value is a direct deduction in cents) /
// percent_bp (discount_value is basis points, 10000=100%); threshold_cents is
// the usage threshold (list >= threshold); stackable=true allows merging with
// other stackable coupons.
type CouponConfig struct {
	Code           string `json:"code"`
	Name           string `json:"name"`
	GameId         string `json:"game_id"`
	SkuId          string `json:"sku_id,optional"` // empty = all skus
	ThresholdCents int64  `json:"threshold_cents,optional"`
	DiscountType   string `json:"discount_type"`
	DiscountValue  int64  `json:"discount_value"`
	Stackable      bool   `json:"stackable,optional"`
	PerUserLimit   int64  `json:"per_user_limit,optional"`
	TotalCount     int64  `json:"total_count,optional"`
	StartAt        string `json:"start_at"`
	EndAt          string `json:"end_at"`
}

type CreateCouponRequest struct {
	CouponConfig
}

type UpdateCouponRequest struct {
	Id int64 `path:"id"`
	CouponConfig
}

type CouponPathRequest struct {
	Id int64 `path:"id"`
}

type CouponListRequest struct {
	GameId string `form:"game_id,optional"`
	Status string `form:"status,optional"`
}

type CouponView struct {
	Id             int64  `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	GameId         string `json:"game_id"`
	SkuId          string `json:"sku_id"`
	ThresholdCents int64  `json:"threshold_cents"`
	DiscountType   string `json:"discount_type"`
	DiscountValue  int64  `json:"discount_value"`
	Stackable      bool   `json:"stackable"`
	PerUserLimit   int64  `json:"per_user_limit"`
	TotalCount     int64  `json:"total_count"`
	StartAt        string `json:"start_at"`
	EndAt          string `json:"end_at"`
	Status         string `json:"status"`
	UsedCount      int64  `json:"used_count"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type CouponResponse struct {
	Coupon CouponView `json:"coupon"`
}

type CouponListResponse struct {
	Items []CouponView `json:"items"`
}

// ClaimCouponRequest player claims (coupon_id path; request_id idempotency
// key).
type ClaimCouponRequest struct {
	Id        int64  `path:"id"`
	RequestId string `json:"request_id"`
}

type UserCouponView struct {
	Id            int64  `json:"id"`
	CouponId      int64  `json:"coupon_id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	Status        string `json:"status"`
	ClaimedAt     string `json:"claimed_at"`
	LockedOrderId string `json:"locked_order_id,omitempty"`
	UsedAt        string `json:"used_at"`
}

type ClaimCouponResponse struct {
	Coupon UserCouponView `json:"coupon"`
}

type MyCouponsResponse struct {
	Items []UserCouponView `json:"items"`
}
