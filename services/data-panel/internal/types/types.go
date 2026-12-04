package types

// PlayerStat is the accumulated player stats row for one player in one game.
// Counts are monotonically accumulated (incremental ingestion, never regresses); win_rate/kd are
// computed on the read side and not persisted.
type PlayerStat struct {
	GameId       string  `json:"game_id"`
	GameTitle    string  `json:"game_title"`
	Matches      int64   `json:"matches"`
	Wins         int64   `json:"wins"`
	WinRate      float64 `json:"win_rate"`
	Kills        int64   `json:"kills"`
	Deaths       int64   `json:"deaths"`
	Assists      int64   `json:"assists"`
	Kd           float64 `json:"kd"`
	Score        int64   `json:"score"`
	RankPoints   int64   `json:"rank_points"`
	LastPlayedAt string  `json:"last_played_at"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

// StatSummary is the player's cross-game summary.
type StatSummary struct {
	UserId          int64   `json:"user_id"`
	TotalMatches    int64   `json:"total_matches"`
	TotalWins       int64   `json:"total_wins"`
	WinRate         float64 `json:"win_rate"`
	TotalKills      int64   `json:"total_kills"`
	TotalDeaths     int64   `json:"total_deaths"`
	TotalAssists    int64   `json:"total_assists"`
	Kd              float64 `json:"kd"`
	TotalScore      int64   `json:"total_score"`
	TotalRankPoints int64   `json:"total_rank_points"`
	GameCount       int64   `json:"game_count"`
	LastPlayedAt    string  `json:"last_played_at"`
}

type GetSummaryReq struct {
	UserId int64 `path:"user_id"`
}

type SummaryResp struct {
	Summary StatSummary `json:"summary"`
}

type ListGameStatsReq struct {
	UserId int64 `path:"user_id"`
	Limit  int64 `form:"limit,optional"`
	Offset int64 `form:"offset,optional"`
}

type GameStatsResp struct {
	Games []PlayerStat `json:"games"`
	Total int64        `json:"total"`
}

type GetGameStatReq struct {
	UserId int64  `path:"user_id"`
	GameId string `path:"game_id"`
}

type PlayerStatResp struct {
	Stat PlayerStat `json:"stat"`
}

// RecordStatReq is the player stats ingestion request: it carries an incremental delta
// (monotonic accumulation semantics); ownership always comes from the JWT user_id, and the body
// does not accept user_id.
type RecordStatReq struct {
	GameId     string `json:"game_id"`
	GameTitle  string `json:"game_title,optional"`
	Matches    int64  `json:"matches,optional"`
	Wins       int64  `json:"wins,optional"`
	Kills      int64  `json:"kills,optional"`
	Deaths     int64  `json:"deaths,optional"`
	Assists    int64  `json:"assists,optional"`
	Score      int64  `json:"score,optional"`
	RankPoints int64  `json:"rank_points,optional"`
	PlayedAt   string `json:"played_at,optional"`
}

type RecordedStatResp struct {
	Code    int64      `json:"code"`
	Message string     `json:"message"`
	Stat    PlayerStat `json:"stat"`
}

// ---- GP-402 analytics event domain (F24) ----

// AnalyticsEventIn is a single platform fact event ingested S2S: fact fields such as amount
// and order are only reported by the service that produced the fact, and the ingestion side does
// not validate amounts (billing reconciliation happens on the query side).
type AnalyticsEventIn struct {
	EventId     string `json:"event_id"`
	EventType   string `json:"event_type"`
	UserId      int64  `json:"user_id,optional"`
	GameId      string `json:"game_id,optional"`
	ActivityId  int64  `json:"activity_id,optional"`
	OrderId     string `json:"order_id,optional"`
	AmountCents int64  `json:"amount_cents,optional"`
	// Currency is the GP-402 currency (ISO 4217, at most 8 chars; carried by amount events only,
	// empty = platform default currency)
	Currency   string `json:"currency,optional"`
	Channel    string `json:"channel,optional"`     // GP-403 channel identifier (at most 64 chars, not rejected when outside the allowlist)
	PartnerId  int64  `json:"partner_id,optional"`  // GP-404 partner attribution (settled by the producer, the row-level isolation key)
	OccurredAt string `json:"occurred_at,optional"` // RFC3339; empty means the ingestion time is used
}

// IngestAnalyticsReq POST /internal/events batch ingestion (max 500 per batch,
// event_id idempotent: duplicates ignore the whole row).
type IngestAnalyticsReq struct {
	Events []AnalyticsEventIn `json:"events"`
}

type IngestAnalyticsResp struct {
	Accepted int64 `json:"accepted"`
}

// AnalyticsOverviewReq GET /api/v1/analytics/overview: aggregate by event type within the period
// (base data for the funnel). from/to accept RFC3339 or a 10-char date (including the full-day
// boundary); types is a comma-separated filter, empty means all.
type AnalyticsOverviewReq struct {
	From   string `form:"from,optional"`
	To     string `form:"to,optional"`
	GameId string `form:"game_id,optional"`
	Types  string `form:"types,optional"`
}

type AnalyticsTypeCount struct {
	EventType   string `json:"event_type"`
	Events      int64  `json:"events"`
	Users       int64  `json:"users"`
	AmountCents int64  `json:"amount_cents"`
}

type AnalyticsOverviewResp struct {
	From   string               `json:"from"`
	To     string               `json:"to"`
	GameId string               `json:"game_id,omitempty"`
	Items  []AnalyticsTypeCount `json:"items"`
}

// AnalyticsFunnelReq GET /api/v1/analytics/funnel: fixed funnel stages
// register→active→download→payment (conversion rate computed from distinct users per stage).
type AnalyticsFunnelReq struct {
	From   string `form:"from,optional"`
	To     string `form:"to,optional"`
	GameId string `form:"game_id,optional"`
}

type AnalyticsFunnelStage struct {
	Stage       string  `json:"stage"`
	Users       int64   `json:"users"`
	Events      int64   `json:"events"`
	OverallConv float64 `json:"overall_conv"` // ratio to the first stage (register) user count
	StepConv    float64 `json:"step_conv"`    // ratio to the previous stage user count; the first stage is always 1
}

type AnalyticsFunnelResp struct {
	From   string                 `json:"from"`
	To     string                 `json:"to"`
	GameId string                 `json:"game_id,omitempty"`
	Stages []AnalyticsFunnelStage `json:"stages"`
}

// AnalyticsRetentionReq GET /api/v1/analytics/retention: computes next-day/N-day retention from
// the daily active user pairs by eventType (date arithmetic is done on the Go side, SQL stays
// dialect-neutral). window is capped at 30 days.
type AnalyticsRetentionReq struct {
	EventType string `form:"event_type,optional,default=login"`
	From      string `form:"from,optional"`
	To        string `form:"to,optional"`
	Window    int64  `form:"window,optional,default=7"`
}

type AnalyticsRetentionCell struct {
	Retention float64 `json:"retention"`
	Users     int64   `json:"users"`
}

type AnalyticsCohortRow struct {
	Day       string                            `json:"day"`
	Size      int64                             `json:"size"`
	Retention map[string]AnalyticsRetentionCell `json:"retention"`
}

type AnalyticsRetentionResp struct {
	EventType string               `json:"event_type"`
	From      string               `json:"from"`
	To        string               `json:"to"`
	Window    int64                `json:"window"`
	Cohorts   []AnalyticsCohortRow `json:"cohorts"`
}

// AnalyticsActivityReq GET /api/v1/analytics/activities/:id/effect: activity effect
// (reward count/participants/reward amount, from reward_granted event facts).
type AnalyticsActivityReq struct {
	Id int64 `path:"id"`
}

type AnalyticsActivityEffect struct {
	ActivityId   int64 `json:"activity_id"`
	Grants       int64 `json:"grants"`
	Participants int64 `json:"participants"`
	RewardCents  int64 `json:"reward_cents"`
}

type AnalyticsActivityResp struct {
	Activity AnalyticsActivityEffect `json:"activity"`
}

// AnalyticsReconciliationReq GET /api/v1/analytics/reconciliation: billing reconciliation
// (F24) — aggregates paid/refund event counts and amounts by game, reconciled against the
// payments statement.
type AnalyticsReconciliationReq struct {
	From string `form:"from,optional"`
	To   string `form:"to,optional"`
}

type AnalyticsReconciliationRow struct {
	GameId string `json:"game_id"`
	// Currency bucketing (GP-402): empty currency is merged under the platform default CNY; with
	// multiple currencies rows split by currency, avoiding mixing amounts across currencies into
	// one GMV.
	Currency    string `json:"currency"`
	PaidCount   int64  `json:"paid_count"`
	PaidCents   int64  `json:"paid_cents"`
	RefundCount int64  `json:"refund_count"`
	RefundCents int64  `json:"refund_cents"`
}

type AnalyticsReconciliationResp struct {
	From  string                       `json:"from"`
	To    string                       `json:"to"`
	Items []AnalyticsReconciliationRow `json:"items"`
}

// AnalyticsChannelEffectReq GET /api/v1/analytics/channels: channel effect
// (F22/GP-403) — registrations and paid amounts aggregated by channel identifier; a row with an
// empty channel is organic traffic. When game_id is non-empty only that game's payments are counted.
type AnalyticsChannelEffectReq struct {
	From   string `form:"from,optional"`
	To     string `form:"to,optional"`
	GameId string `form:"game_id,optional"`
}

type AnalyticsChannelEffectRow struct {
	Channel       string `json:"channel"`
	Registrations int64  `json:"registrations"`
	Users         int64  `json:"users"`
	PaidCents     int64  `json:"paid_cents"`
}

type AnalyticsChannelEffectResp struct {
	From  string                      `json:"from"`
	To    string                      `json:"to"`
	Items []AnalyticsChannelEffectRow `json:"items"`
}

// AnalyticsPartnerReq GET /api/v1/analytics/partner: partner self-service data (GP-404 F12).
// The role must be a partner bound in game-catalog; data is isolated by partner_id at row level
// (only events under the partner are counted); from/to semantics are the same as overview.
type AnalyticsPartnerReq struct {
	From string `form:"from,optional"`
	To   string `form:"to,optional"`
}

type AnalyticsPartnerResp struct {
	From      string               `json:"from"`
	To        string               `json:"to"`
	PartnerId int64                `json:"partner_id"`
	Items     []AnalyticsTypeCount `json:"items"`
}

// AnalyticsPartnerTrendReq GET /api/v1/analytics/partner/trend: partner self-service daily/weekly
// trend (GP-404). granularity=day|week (default day); row-level isolation the same as partner.
type AnalyticsPartnerTrendReq struct {
	From        string `form:"from,optional"`
	To          string `form:"to,optional"`
	Granularity string `form:"granularity,optional,default=day"`
}

type AnalyticsTrendPoint struct {
	Bucket string `json:"bucket"`
	Events int64  `json:"events"`
	Users  int64  `json:"users"`
}

type AnalyticsPartnerTrendResp struct {
	From        string                `json:"from"`
	To          string                `json:"to"`
	PartnerId   int64                 `json:"partner_id"`
	Granularity string                `json:"granularity"`
	Items       []AnalyticsTrendPoint `json:"items"`
}

// AnalyticsPartnerRetentionReq GET /api/v1/analytics/partner/retention: partner self-service
// retention (GP-404), semantics exactly the same as the admin-side /analytics/retention (the
// first active day within the window as the anchor, D0..Dwindow offsets), only the row-level
// isolation by partner_id differs.
type AnalyticsPartnerRetentionReq struct {
	EventType string `form:"event_type,optional,default=login"`
	From      string `form:"from,optional"`
	To        string `form:"to,optional"`
	Window    int64  `form:"window,optional,default=7"`
}

type AnalyticsPartnerRetentionResp struct {
	EventType string               `json:"event_type"`
	From      string               `json:"from"`
	To        string               `json:"to"`
	Window    int64                `json:"window"`
	PartnerId int64                `json:"partner_id"`
	Cohorts   []AnalyticsCohortRow `json:"cohorts"`
}

// AnalyticsPartnerByGameReq GET /api/v1/analytics/partner/by_game: partner self-service
// drill-down details by game (GP-404). Row-level isolation the same as partner (the partner's
// games take precedence).
type AnalyticsPartnerByGameReq struct {
	From string `form:"from,optional"`
	To   string `form:"to,optional"`
}

type AnalyticsPartnerGame struct {
	GameId string               `json:"game_id"`
	Items  []AnalyticsTypeCount `json:"items"`
}

type AnalyticsPartnerByGameResp struct {
	From      string                 `json:"from"`
	To        string                 `json:"to"`
	PartnerId int64                  `json:"partner_id"`
	Games     []AnalyticsPartnerGame `json:"games"`
}
