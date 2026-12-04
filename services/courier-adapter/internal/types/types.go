package types

import "github.com/tappi/tappi/services/courier-adapter/courier"

// Capabilities the capabilities enabled per game (GP-002: decoupled from the "co-distribution" tags).
// Fields are optional: go-zero strict parsing requires explicit tags; unset means false.
type Capabilities struct {
	Login    bool `json:"login,optional"`
	Payment  bool `json:"payment,optional"`
	Download bool `json:"download,optional"`
	Support  bool `json:"support,optional"`
}

// UpsertMappingRequest admin-plane mapping write (operator/platform_admin).
// Env/PartnerId use explicit json names (go-zero binds unnamed fields to the
// Go field names Env/PartnerId, so the admin API sending env/partnerId would
// silently drop the fields → always prod/0, verified in testing).
type UpsertMappingRequest struct {
	Id            string       `path:"id"`
	CourierGameId string       `json:"courierGameId"`
	Env           string       `json:"env,default=prod"`
	PartnerId     int64        `json:"partnerId,default=0"`
	Capabilities  Capabilities `json:"capabilities"`
}

// MappingResponse the mapping read-back.
type MappingResponse struct {
	SpawnGameId   string       `json:"spawnGameId"`
	CourierGameId string       `json:"courierGameId"`
	Env           string       `json:"env"`
	PartnerId     int64        `json:"partnerId"`
	Capabilities  Capabilities `json:"capabilities"`
}

// GameSessionRequest enter a game (start a game session).
type GameSessionRequest struct {
	Id string `path:"id"`
}

// GameSessionResponse the launch ticket (short-lived, one-time, bound to game_id).
type GameSessionResponse struct {
	Ticket    string `json:"ticket"`
	ExpiresAt string `json:"expiresAt"`
	GameId    string `json:"gameId"` // courier_game_id
	Env       string `json:"env"`
}

// RedeemRequest ticket redemption.
type RedeemRequest struct {
	Ticket string `json:"ticket"`
}

// RedeemAccount the Courier account summary (the sessionDTO.account shape).
type RedeemAccount struct {
	Id     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// RedeemResponse the scope-bound token (issued one-time; a second redemption returns 404).
type RedeemResponse struct {
	Account          RedeemAccount `json:"account"`
	AccessToken      string        `json:"accessToken"`
	AccessExpiresAt  string        `json:"accessExpiresAt"`
	RefreshToken     string        `json:"refreshToken"`
	RefreshExpiresAt string        `json:"refreshExpiresAt"`
}

// DeleteAccountRequest deregistration sync (initiated on the Spawn side).
type DeleteAccountRequest struct {
	Id string `path:"id"`
}

// CancelDeleteRequest grace-period revocation of a deregistration.
type CancelDeleteRequest struct {
	Id          string `path:"id"`
	CancelToken string `json:"cancelToken"`
}

// DeleteResultResponse Courier deregistration request passed through (fields optional).
type DeleteResultResponse struct {
	Status        string `json:"status"`
	CancelToken   string `json:"cancelToken,omitempty"`
	PendingDelete bool   `json:"pendingDelete,omitempty"`
	DeletedAt     string `json:"deletedAt,omitempty"`
}

// ListAuditResponse the adapter-domain audit log (most recent records).
type ListAuditResponse struct {
	Items []AuditItem `json:"items"`
}

type AuditItem struct {
	Id           int64  `json:"id"`
	ActorId      int64  `json:"actorId"`
	Action       string `json:"action"`
	ResourceType string `json:"resourceType"`
	ResourceId   string `json:"resourceId"`
	Detail       string `json:"detail"`
	Ip           string `json:"ip"`
	CreatedAt    string `json:"createdAt"`
}

// --- GP-307 after-sales tickets (Courier SupportProvider adaptation, contract Frozen v1.1) ---

// CreateSupportTicketRequest ticket creation: title/body/category follow the
// Courier contract; serverId enters the context after Spawn validates its
// game-server ownership; orderId is passed through; context is a set of
// business-defined keys (auto-attached keys cannot be overridden, enforced by Spawn).
type CreateSupportTicketRequest struct {
	Id       string         `path:"id"`
	Title    string         `json:"title"`
	Body     string         `json:"body"`
	Category string         `json:"category,optional"`
	ServerId string         `json:"serverId,optional"`
	OrderId  string         `json:"orderId,optional"`
	Context  map[string]any `json:"context,optional"`
}

// SupportTicketPathRequest the ticket path (game + ticket id).
type SupportTicketPathRequest struct {
	Id       string `path:"id"`
	TicketId string `path:"ticketId"`
}

// AppendSupportTicketRequest append a ticket message.
type AppendSupportTicketRequest struct {
	Id       string `path:"id"`
	TicketId string `path:"ticketId"`
	Body     string `json:"body"`
}

// SupportTicketListRequest my ticket list (limit/cursor passed through per the contract).
type SupportTicketListRequest struct {
	Id     string `path:"id"`
	Limit  string `form:"limit,optional"`
	Cursor string `form:"cursor,optional"`
}

// SupportFaqRequest FAQ search (empty keyword = full set).
type SupportFaqRequest struct {
	Id      string `path:"id"`
	Keyword string `form:"keyword,optional"`
	Limit   string `form:"limit,optional"`
}

// SupportTicketResponse the ticket creation result (the Courier ticket verbatim).
type SupportTicketResponse struct {
	Ticket courier.SupportTicket `json:"ticket"`
}

// SupportTicketListResponse the ticket list page.
type SupportTicketListResponse struct {
	Items      []courier.SupportTicket `json:"items"`
	NextCursor string                  `json:"nextCursor"`
}

// SupportTicketDetailResponse the ticket detail: the processing trail = messages (ascending).
type SupportTicketDetailResponse struct {
	Ticket   courier.SupportTicket    `json:"ticket"`
	Messages []courier.SupportMessage `json:"messages"`
}

// SupportMessageResponse the appended message result.
type SupportMessageResponse struct {
	Message courier.SupportMessage `json:"message"`
}

// SupportFaqResponse the FAQ list.
type SupportFaqResponse struct {
	Items []courier.SupportFAQ `json:"items"`
}
