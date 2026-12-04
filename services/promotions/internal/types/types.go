package types

import "encoding/json"

// GP-301 activity foundation types.

// ActivityConfig is the activity config (server-side config domain,
// client-provided amounts/rules are not trusted). Empty ServerIds = all
// servers; empty Channel = all channels; Audience/Trigger/Limits/Rewards
// are structured configs (GP-302/303/305 define their respective specs).
type ActivityConfig struct {
	Name       string         `json:"name"`
	GameId     string         `json:"game_id"`
	Timezone   string         `json:"timezone"`
	StartAt    string         `json:"start_at"`
	EndAt      string         `json:"end_at"`
	ServerIds  []int64        `json:"server_ids,optional"`
	Channel    string         `json:"channel,optional"`
	Audience   map[string]any `json:"audience,optional"`
	Trigger    map[string]any `json:"trigger,optional"`
	Limits     map[string]any `json:"limits,optional"`
	Stackable  bool           `json:"stackable,optional"`
	StackGroup string         `json:"stack_group,optional"`
	Rewards    map[string]any `json:"rewards,optional"`
}

// CreateActivityRequest creates an activity (stored as draft).
type CreateActivityRequest struct {
	ActivityConfig
}

// UpdateActivityRequest updates an activity (drafts only).
type UpdateActivityRequest struct {
	Id int64 `path:"id"`
	ActivityConfig
}

type ActivityPathRequest struct {
	Id int64 `path:"id"`
}

type ActivityListRequest struct {
	GameId string `form:"game_id,optional"`
	Status string `form:"status,optional"`
}

// ActivityView is the activity config view.
type ActivityView struct {
	Id             int64          `json:"id"`
	Name           string         `json:"name"`
	GameId         string         `json:"game_id"`
	Status         string         `json:"status"`
	Timezone       string         `json:"timezone"`
	StartAt        string         `json:"start_at"`
	EndAt          string         `json:"end_at"`
	ServerIds      []int64        `json:"server_ids"`
	Channel        string         `json:"channel"`
	Audience       map[string]any `json:"audience"`
	Trigger        map[string]any `json:"trigger"`
	Limits         map[string]any `json:"limits"`
	Stackable      bool           `json:"stackable"`
	StackGroup     string         `json:"stack_group"`
	Rewards        map[string]any `json:"rewards"`
	CurrentVersion int64          `json:"current_version"`
	CreatedBy      int64          `json:"created_by"`
	CreatedAt      string         `json:"created_at"`
	UpdatedAt      string         `json:"updated_at"`
}

type ActivityResponse struct {
	Activity ActivityView `json:"activity"`
}

type ActivityListResponse struct {
	Items []ActivityView `json:"items"`
}

// VersionView is the version snapshot view (immutable).
type VersionView struct {
	Id          int64          `json:"id"`
	ActivityId  int64          `json:"activity_id"`
	Version     int64          `json:"version"`
	Snapshot    map[string]any `json:"snapshot"`
	PublishedBy int64          `json:"published_by"`
	PublishedAt string         `json:"published_at"`
}

type VersionListResponse struct {
	Items []VersionView `json:"items"`
}

// AuditListRequest lists the activity audit log (optional activity_id
// filter).
type AuditListRequest struct {
	ActivityId int64 `form:"activity_id,optional"`
}

type AuditView struct {
	Id         int64  `json:"id"`
	ActivityId int64  `json:"activity_id"`
	ActorId    int64  `json:"actor_id"`
	ActorRole  string `json:"actor_role"`
	Action     string `json:"action"`
	Detail     string `json:"detail"`
	Ip         string `json:"ip"`
	CreatedAt  string `json:"created_at"`
}

type AuditListResponse struct {
	Items []AuditView `json:"items"`
}

// GP-302 multiplier bonus evaluation types.

// RewardEvaluateRequest is the order fact push (payments S2S; base quantity
// comes from server-side product config, not client reports). AudienceType
// is the player's audience tag (optional; must be equal to hit when the
// activity targets an audience).
type RewardEvaluateRequest struct {
	OrderId      string `json:"order_id"`
	GameId       string `json:"game_id"`
	ServerId     int64  `json:"server_id"`
	RoleId       string `json:"role_id"`
	AccountId    string `json:"account_id"`
	SkuId        string `json:"sku_id"`
	ProductId    string `json:"product_id"`
	Channel      string `json:"channel"`
	PaidCents    int64  `json:"paid_cents"`
	Currency     string `json:"currency"`
	PaidAt       string `json:"paid_at"`
	BaseQuantity int64  `json:"base_quantity"`
	AudienceType string `json:"audience_type,optional"`
	// GP-303 first-purchase/cumulative-recharge order facts (payments
	// computes and pushes these from its projections):
	// FirstPurchase = no earlier PAID/DELIVERED order for the same account
	// and game; CumulativeCents = net cumulative recharge (PAID/DELIVERED
	// paid total − EXECUTED refunds)
	FirstPurchase   bool  `json:"first_purchase,optional"`
	CumulativeCents int64 `json:"cumulative_cents,optional"`
}

// GP-303 returning-player signal report (courier-adapter S2S, after a game
// session is issued): account×game activity fact. ActiveAt defaults to the
// ingestion time.
type InternalPlayerActivityRequest struct {
	AccountId string `json:"account_id"`
	GameId    string `json:"game_id"`
	ActiveAt  string `json:"active_at,optional"`
}

// RewardGrantView is the reward grant ledger view.
type RewardGrantView struct {
	Id              int64           `json:"id"`
	OrderId         string          `json:"order_id"`
	ActivityId      int64           `json:"activity_id"`
	ActivityVersion int64           `json:"activity_version"`
	GameId          string          `json:"game_id"`
	ServerId        int64           `json:"server_id"`
	RoleId          string          `json:"role_id"`
	AccountId       string          `json:"account_id"`
	SkuId           string          `json:"sku_id"`
	PaidCents       int64           `json:"paid_cents"`
	Currency        string          `json:"currency"`
	BaseQuantity    int64           `json:"base_quantity"`
	ExtraQuantity   int64           `json:"extra_quantity"`
	TotalQuantity   int64           `json:"total_quantity"`
	RateMode        string          `json:"rate_mode"`
	RateBp          int64           `json:"rate_bp"`
	RuleType        string          `json:"rule_type"`
	Milestone       int64           `json:"milestone"`
	Status          string          `json:"status"`
	Snapshot        json.RawMessage `json:"snapshot"`
	GrantedAt       string          `json:"granted_at"`
}

// RewardSkip is a not-granted detail (stacking exclusion/limit/zero bonus).
type RewardSkip struct {
	ActivityId int64  `json:"activity_id"`
	Reason     string `json:"reason"`
}

// RewardEvaluateResponse is the evaluation result (Replay = same-order
// replay, returns the already-granted facts).
type RewardEvaluateResponse struct {
	OrderId string            `json:"order_id"`
	Replay  bool              `json:"replay"`
	Grants  []RewardGrantView `json:"grants"`
	Skipped []RewardSkip      `json:"skipped"`
	// Revoked GP-303 refund revocation: set to revoked when the net
	// cumulative recharge drops below an already-granted tier
	Revoked []RewardGrantView `json:"revoked"`
}

// RewardGrantListRequest is the admin-surface ledger query (all filters
// optional).
type RewardGrantListRequest struct {
	ActivityId int64  `form:"activity_id,optional"`
	OrderId    string `form:"order_id,optional"`
	GameId     string `form:"game_id,optional"`
	AccountId  string `form:"account_id,optional"`
}

// RewardGrantListResponse is the admin-surface ledger list.
type RewardGrantListResponse struct {
	Grants []RewardGrantView `json:"grants"`
}

// GP-304 gift pack types.

// GiftPackConfig is the gift pack config (server-side config domain). With
// CodeRequired=true, content is redeemed via a redemption code (stock =
// code pool); false means direct delivery (unlimited stock, content
// delivered via the game-server seam).
type GiftPackConfig struct {
	Name         string         `json:"name"`
	GameId       string         `json:"game_id"`
	Description  string         `json:"description,optional"`
	Timezone     string         `json:"timezone"`
	StartAt      string         `json:"start_at"`
	EndAt        string         `json:"end_at"`
	ServerIds    []int64        `json:"server_ids,optional"`
	Channel      string         `json:"channel,optional"`
	Audience     map[string]any `json:"audience,optional"`
	PerUserLimit int64          `json:"per_user_limit,optional"`
	TotalLimit   int64          `json:"total_limit,optional"` // total claim cap (stock budget, 0 = unlimited)
	CodeRequired bool           `json:"code_required,optional"`
	Content      map[string]any `json:"content"`
}

type CreateGiftPackRequest struct {
	GiftPackConfig
}

type UpdateGiftPackRequest struct {
	Id int64 `path:"id"`
	GiftPackConfig
}

type GiftPackPathRequest struct {
	Id int64 `path:"id"`
}

type GiftPackListRequest struct {
	GameId string `form:"game_id,optional"`
	Status string `form:"status,optional"`
}

// GiftPackView is the gift pack config view.
type GiftPackView struct {
	Id           int64          `json:"id"`
	Name         string         `json:"name"`
	GameId       string         `json:"game_id"`
	Description  string         `json:"description"`
	Status       string         `json:"status"`
	Timezone     string         `json:"timezone"`
	StartAt      string         `json:"start_at"`
	EndAt        string         `json:"end_at"`
	ServerIds    []int64        `json:"server_ids"`
	Channel      string         `json:"channel"`
	Audience     map[string]any `json:"audience"`
	PerUserLimit int64          `json:"per_user_limit"`
	TotalLimit   int64          `json:"total_limit"`
	CodeRequired bool           `json:"code_required"`
	Content      map[string]any `json:"content"`
	CreatedBy    int64          `json:"created_by"`
	CreatedAt    string         `json:"created_at"`
	UpdatedAt    string         `json:"updated_at"`
}

type GiftPackResponse struct {
	GiftPack GiftPackView `json:"gift_pack"`
}

type GiftPackListResponse struct {
	Items []GiftPackView `json:"items"`
}

// PlayerGiftPackView is the player-facing view (includes remaining stock
// and claimed count).
type PlayerGiftPackView struct {
	GiftPackView
	AvailableCodes int64 `json:"available_codes"`
	ClaimedCount   int64 `json:"claimed_count"`
}

type PlayerGiftPackListResponse struct {
	Items []PlayerGiftPackView `json:"items"`
}

// ImportCodesRequest bulk-imports code stock.
type ImportCodesRequest struct {
	Id    int64    `path:"id"`
	Codes []string `json:"codes"`
}

type ImportCodesResponse struct {
	Imported  int `json:"imported"`
	Duplicate int `json:"duplicate"`
}

type CodeListRequest struct {
	Id     int64  `path:"id"`
	Status string `form:"status,optional"`
}

type CodeListResponse struct {
	Codes []CodeView `json:"codes"`
}

type CodeView struct {
	Id        int64  `json:"id"`
	PackId    int64  `json:"pack_id"`
	Code      string `json:"code"`
	Status    string `json:"status"`
	AccountId string `json:"account_id"`
	ClaimId   int64  `json:"claim_id"`
	IssuedAt  string `json:"issued_at"`
	UsedAt    string `json:"used_at"`
	CreatedAt string `json:"created_at"`
}

// ClaimGiftPackRequest is a player claim (server_id/role_id anchor the
// server role; audience_type is the targeted audience tag, required to
// match for targeted packs; request_id is the idempotency key).
type ClaimGiftPackRequest struct {
	Id           int64  `path:"id"`
	ServerId     int64  `json:"server_id,optional"`
	RoleId       string `json:"role_id,optional"`
	AudienceType string `json:"audience_type,optional"`
	RequestId    string `json:"request_id"`
}

type ClaimGiftPackResponse struct {
	Claim ClaimView `json:"claim"`
	Code  *CodeView `json:"code,omitempty"`
}

type ClaimView struct {
	Id         int64  `json:"id"`
	PackId     int64  `json:"pack_id"`
	AccountId  string `json:"account_id"`
	GameId     string `json:"game_id"`
	ServerId   int64  `json:"server_id"`
	RoleId     string `json:"role_id"`
	ClaimIndex int64  `json:"claim_index"`
	RequestId  string `json:"request_id"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
}

type ClaimListResponse struct {
	Claims []ClaimView `json:"claims"`
}

// ClaimListAdminRequest filters claim records on the admin surface (all
// optional).
type ClaimListAdminRequest struct {
	PackId    int64  `form:"pack_id,optional"`
	AccountId string `form:"account_id,optional"`
}

// RedeemGiftPackRequest is the game-server redemption callback (S2S
// signed): marks issued → used.
type RedeemGiftPackRequest struct {
	CodeId int64 `json:"code_id"`
	PackId int64 `json:"pack_id"`
}

// ---- GP-301 activity snapshot runtime consumption (player/game-server reads) ----

// RuntimeActivity is the player-facing activity display summary (parsed
// from a published version snapshot, in window). No budget (budget_cents is
// a finance concern, not sent) and no audience/trigger details.
type RuntimeActivity struct {
	Id         int64          `json:"id"`
	Version    int64          `json:"version"`
	Name       string         `json:"name"`
	StartAt    string         `json:"start_at"`
	EndAt      string         `json:"end_at"`
	Stackable  bool           `json:"stackable"`
	StackGroup string         `json:"stack_group,omitempty"`
	Rewards    map[string]any `json:"rewards"`
	Limits     map[string]any `json:"limits,omitempty"`
}

// RuntimeActivityListResponse is the player-facing activity list (public
// read).
type RuntimeActivityListResponse struct {
	Items []RuntimeActivity `json:"items"`
}

// RuntimeSnapshot is the game-server-facing activity snapshot (S2S full:
// the raw immutable snapshot JSON).
type RuntimeSnapshot struct {
	ActivityId int64           `json:"activity_id"`
	Version    int64           `json:"version"`
	Snapshot   json.RawMessage `json:"snapshot"`
}

// RuntimeSnapshotListResponse is the game-server-facing activity snapshot
// list.
type RuntimeSnapshotListResponse struct {
	Items []RuntimeSnapshot `json:"items"`
}

// RuntimeGamePathRequest carries the path gameId (runtime activity reads).
type RuntimeGamePathRequest struct {
	GameId string `path:"gameId"`
}
