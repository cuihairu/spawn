package types

// Game defines the client-visible game structure
type Game struct {
	Id               string   `json:"id"`
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Genres           []string `json:"genres"`
	Platforms        []string `json:"platforms"`
	ReleaseDate      string   `json:"release_date"`
	Developer        string   `json:"developer"`
	Publisher        string   `json:"publisher"`
	Tags             []string `json:"tags"`
	Score            float64  `json:"score"`
	TrendingScore    int      `json:"trending_score"`
	CoverImage       string   `json:"cover_image"`
	Screenshots      []string `json:"screenshots"`
	VideoUrl         string   `json:"video_url"`
	Changelog        string   `json:"changelog"`
	DeveloperWebsite string   `json:"developer_website"`
	StoreLink        string   `json:"store_link"`
	DownloadUrl      string   `json:"download_url"`
	PlayUrl          string   `json:"play_url"`
	Status           string   `json:"status"`
	ReviewReason     string   `json:"review_reason"`
}

type ListGamesRequest struct {
	Keyword  string `form:"keyword,optional"`
	Genre    string `form:"genre,optional"`
	Platform string `form:"platform,optional"`
	Tag      string `form:"tag,optional"`
	Limit    int64  `form:"limit,default=20"`
	Offset   int64  `form:"offset,default=0"`
	Sort     string `form:"sort,default=popularity"`
}

type ListGamesResponse struct {
	Games  []Game `json:"games"`
	Total  int    `json:"total"`
	Limit  int64  `json:"limit"`
	Offset int64  `json:"offset"`
}

type GetGameDetailRequest struct {
	Id string `path:"id"`
}

type FeaturedGamesRequest struct {
	Limit int64 `form:"limit,default=6"`
}

type RecommendationsRequest struct {
	UserId string `form:"userId,optional"`
	Genres string `form:"genres,optional"`
	Limit  int64  `form:"limit,default=5"`
}

type RecommendationsResponse struct {
	Games []Game `json:"games"`
}

type CreateGameRequest struct {
	Title            string   `json:"title"`
	Description      string   `json:"description"`
	Genres           []string `json:"genres"`
	Platforms        []string `json:"platforms"`
	ReleaseDate      string   `json:"release_date"`
	Developer        string   `json:"developer"`
	Publisher        string   `json:"publisher"`
	Tags             []string `json:"tags"`
	Score            float64  `json:"score"`
	CoverImage       string   `json:"cover_image"`
	Screenshots      []string `json:"screenshots,optional"`
	VideoUrl         string   `json:"video_url,optional"`
	Changelog        string   `json:"changelog,optional"`
	DeveloperWebsite string   `json:"developer_website,optional"`
	StoreLink        string   `json:"store_link,optional"`
	DownloadUrl      string   `json:"download_url,optional"`
	PlayUrl          string   `json:"play_url,optional"`
}

// UpdateGameTagsRequest replaces the game tags wholesale (ops maintenance entry,
// e.g. flagging "co-op publishing").
type UpdateGameTagsRequest struct {
	Id   string   `path:"id"`
	Tags []string `json:"tags"`
}

// GameDetailResponse detail view (GP-401 adds the player rating aggregate;
// kept separate from the ops editorial score).
type GameDetailResponse struct {
	Game   Game              `json:"game"`
	Rating RatingSummaryView `json:"rating"`
}

type FeaturedGamesResponse struct {
	Games []Game `json:"games"`
}

// ==================== GP-103 ops admin ====================

// Partner is the partner entity (response view).
type Partner struct {
	Id           int64  `json:"id"`
	Name         string `json:"name"`
	ContactEmail string `json:"contact_email"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
}

// GameOwnership is game ownership (response view).
type GameOwnership struct {
	GameId    string `json:"game_id"`
	PartnerId int64  `json:"partner_id"`
	GrantedBy int64  `json:"granted_by"`
	GrantedAt string `json:"granted_at"`
	Status    string `json:"status"`
}

// GameReview is a review submission record (response view).
type GameReview struct {
	Id           int64  `json:"id"`
	GameId       string `json:"game_id"`
	VersionId    string `json:"version_id"`
	SubmittedBy  int64  `json:"submitted_by"`
	SubmittedAt  string `json:"submitted_at"`
	Status       string `json:"status"`
	ReviewerId   int64  `json:"reviewer_id"`
	ReviewReason string `json:"review_reason"`
	ReviewedAt   string `json:"reviewed_at"`
}

// GameVersion is a game version / channel package (response view). Downloadable
// is a derived field: true when the package is hosted by the platform
// (storage_url uses the package:// scheme) and the client can use the controlled
// download endpoint (GP-105); external storage is served via storage_url/store
// links (F08).
type GameVersion struct {
	Id              string `json:"id"`
	GameId          string `json:"game_id"`
	Version         string `json:"version"`
	Changelog       string `json:"changelog"`
	PackageName     string `json:"package_name"`
	VersionCode     int64  `json:"version_code"`
	SignFingerprint string `json:"sign_fingerprint"`
	SizeBytes       int64  `json:"size_bytes"`
	Hash            string `json:"hash"`
	StorageUrl      string `json:"storage_url"`
	Status          string `json:"status"`
	ReviewReason    string `json:"review_reason"`
	CreatedAt       string `json:"created_at"`
	Downloadable    bool   `json:"downloadable"`
}

// AuditLog is an audit record (response view).
type AuditLog struct {
	Id           int64  `json:"id"`
	ActorId      int64  `json:"actor_id"`
	ActorRole    string `json:"actor_role"`
	Action       string `json:"action"`
	ResourceType string `json:"resource_type"`
	ResourceId   string `json:"resource_id"`
	BeforeJson   string `json:"before_json"`
	AfterJson    string `json:"after_json"`
	Ip           string `json:"ip"`
	CreatedAt    string `json:"created_at"`
}

// GrantRoleRequest grants/changes a platform role; the partner role requires the
// owning PartnerId.
type GrantRoleRequest struct {
	UserId    int64  `json:"user_id"`
	Role      string `json:"role"`
	PartnerId int64  `json:"partner_id,optional"`
}

type GrantRoleResponse struct {
	UserId    int64  `json:"user_id"`
	Role      string `json:"role"`
	PartnerId int64  `json:"partner_id"`
}

// CreatePartnerRequest creates a new partner entity.
type CreatePartnerRequest struct {
	Name         string `json:"name"`
	ContactEmail string `json:"contact_email,optional"`
}

// SetPartnerStatusRequest suspends/enables a partner.
type SetPartnerStatusRequest struct {
	Id     int64  `path:"id"`
	Status string `json:"status"`
}

type PartnerListResponse struct {
	Partners []Partner `json:"partners"`
}

// AssignOwnershipRequest assigns game ownership (path id = game id).
type AssignOwnershipRequest struct {
	Id        string `path:"id"`
	PartnerId int64  `json:"partner_id"`
}

// ListReviewsRequest queries the review queue.
type ListReviewsRequest struct {
	Status string `form:"status,optional"`
	Limit  int64  `form:"limit,default=20"`
	Offset int64  `form:"offset,default=0"`
}

type ReviewsListResponse struct {
	Reviews []GameReview `json:"reviews"`
	Total   int          `json:"total"`
}

// DecideReviewRequest is a review decision (approve/reject; reject requires a
// reason).
type DecideReviewRequest struct {
	Id       int64  `path:"id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason,optional"`
}

// PartnerSubmitRequest submits profile/version for review (path id = game id).
type PartnerSubmitRequest struct {
	Id        string `path:"id"`
	VersionId string `json:"version_id,optional"`
}

// CreateVersionRequest creates a game version / channel package (path id =
// game id).
type CreateVersionRequest struct {
	Id              string `path:"id"`
	Version         string `json:"version"`
	Changelog       string `json:"changelog,optional"`
	PackageName     string `json:"package_name,optional"`
	VersionCode     int64  `json:"version_code,optional"`
	SignFingerprint string `json:"sign_fingerprint,optional"`
	SizeBytes       int64  `json:"size_bytes,optional"`
	Hash            string `json:"hash,optional"`
	StorageUrl      string `json:"storage_url,optional"`
}

// VersionPathRequest is a version operation (publish/withdraw): path id = game
// id, path versionId = version id.
type VersionPathRequest struct {
	Id        string `path:"id"`
	VersionId string `path:"versionId"`
	// Channel GP-403 channel identifier (optional): channel package tracking.
	// A download carrying a channel counts one channel-package download (invalid
	// channels do not block the download, they are just not counted).
	Channel string `form:"channel,optional"`
}

type VersionListResponse struct {
	Versions []GameVersion `json:"versions"`
}

// LatestVersionResponse is the game's currently published version (GP-105
// public view): storage_url is an internal hosting detail and is always blanked
// on public endpoints; clients use downloadable/hash/size for controlled
// download and integrity verification.
type LatestVersionResponse struct {
	Version GameVersion `json:"version"`
}

// ListAuditRequest is an audit query.
type ListAuditRequest struct {
	ResourceType string `form:"resource_type,optional"`
	Limit        int64  `form:"limit,default=50"`
	Offset       int64  `form:"offset,default=0"`
}

// IdPathRequest carries only the path id (used by listing/unlisting and version
// lists).
type IdPathRequest struct {
	Id string `path:"id"`
}

type AuditListResponse struct {
	Logs  []AuditLog `json:"logs"`
	Total int        `json:"total"`
}

// MeResponse is the current account's platform role (for navigation/entry gating).
type MeResponse struct {
	UserId    int64  `json:"user_id"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	PartnerId int64  `json:"partner_id"`
}

// GP-201 server catalog / top-up targets: partners maintain servers, players
// read open servers publicly.
type GameServer struct {
	Id     int64  `json:"id"`
	GameId string `json:"game_id"`
	Name   string `json:"name"`
	Region string `json:"region"`
	Status string `json:"status"`
	Sort   int64  `json:"sort"`
	// GP-306 server-open schedule: scheduled opening time (RFC3339; empty = not
	// scheduled), shown on the server-open table.
	PlannedOpenAt string `json:"planned_open_at"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// CreateServerRequest creates a server (path id = game id); status defaults to
// open, optional open/maintenance/closed; planned_open_at is the open schedule
// (optional).
type CreateServerRequest struct {
	Id            string `path:"id"`
	Name          string `json:"name"`
	Region        string `json:"region,optional"`
	Status        string `json:"status,optional"`
	Sort          int64  `json:"sort,optional"`
	PlannedOpenAt string `json:"planned_open_at,optional"`
}

// UpdateServerRequest updates a server (rename/migration/status change/open
// schedule); empty fields keep the current values.
type UpdateServerRequest struct {
	Id            string `path:"id"`
	ServerId      int64  `path:"serverId"`
	Name          string `json:"name,optional"`
	Region        string `json:"region,optional"`
	Status        string `json:"status,optional"`
	Sort          int64  `json:"sort,optional"`
	PlannedOpenAt string `json:"planned_open_at,optional"`
}

type ServerListResponse struct {
	Items []GameServer `json:"items"`
}

// GP-306 server-open reservation: players reserve servers that are not yet open
// and receive a reminder when they open (sent only once).
type ServerPathRequest struct {
	Id       string `path:"id"`
	ServerId int64  `path:"serverId"`
}

type ReserveServerResponse struct {
	ServerId      int64  `json:"server_id"`
	GameId        string `json:"game_id"`
	Status        string `json:"status"`
	PlannedOpenAt string `json:"planned_open_at"`
	Created       bool   `json:"created"`
}

type MyReservationView struct {
	GameId        string `json:"game_id"`
	ServerId      int64  `json:"server_id"`
	ServerName    string `json:"server_name"`
	ServerStatus  string `json:"server_status"`
	PlannedOpenAt string `json:"planned_open_at"`
	NotifiedAt    string `json:"notified_at"`
	CreatedAt     string `json:"created_at"`
}

type MyReservationsResponse struct {
	Items []MyReservationView `json:"items"`
}

// InternalReservationUsersResponse S2S: game-dimension deduplicated reservation
// audience (for campaign notifications).
type InternalReservationUsersResponse struct {
	GameId  string  `json:"game_id"`
	UserIds []int64 `json:"user_ids"`
}

// ==================== GP-401 game ratings (F04) ====================

// RateGameRequest is a player rating (1-5 integer stars; a repeat submission
// overwrites the previous rating).
type RateGameRequest struct {
	Id     string `path:"id"`
	Rating int    `json:"rating"`
}

// RatingSummaryView is the rating aggregate (average is the 1-5 mean; with no
// ratings count=0 average=0).
type RatingSummaryView struct {
	Average float64 `json:"average"`
	Count   int64   `json:"count"`
}

type RateGameResponse struct {
	GameId  string            `json:"game_id"`
	Rating  int               `json:"rating"`
	Summary RatingSummaryView `json:"summary"`
}

// CreateGameReviewRequest creates a long review (10-4000 chars; one review per
// game, repeats 409, edits go through PUT).
type CreateGameReviewRequest struct {
	Id      string `path:"id"`
	Content string `json:"content"`
}

// UpdateGameReviewRequest lets the author edit their review (path reviewId is
// the review id).
type UpdateGameReviewRequest struct {
	Id       string `path:"id"`
	ReviewId int64  `path:"reviewId"`
	Content  string `json:"content"`
}

// UserReviewView is a player's long review (public list view; Rating is the
// author's current rating, 0 = not rated; DevReply is the developer's official
// reply, single-entry overwrite style). Non-empty DeletedAt = removed (visible
// only in the admin restore view; not shown in public lists).
type UserReviewView struct {
	Id         int64  `json:"id"`
	GameId     string `json:"game_id"`
	UserId     int64  `json:"user_id"`
	Rating     int    `json:"rating"`
	Content    string `json:"content"`
	DevReply   string `json:"dev_reply"`
	DevReplyBy int64  `json:"dev_reply_by"`
	DevReplyAt string `json:"dev_reply_at"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	DeletedAt  string `json:"deleted_at,omitempty"`
	Votes      int64  `json:"votes"`
}

type GameReviewListRequest struct {
	Id     string `path:"id"`
	Limit  int64  `form:"limit,default=20"`
	Offset int64  `form:"offset,default=0"`
	// Sort ordering: empty or "new" = newest first (default); "votes" = helpful
	// votes descending.
	Sort string `form:"sort,optional"`
}

type GameReviewListResponse struct {
	Items  []UserReviewView `json:"items"`
	Total  int              `json:"total"`
	Limit  int64            `json:"limit"`
	Offset int64            `json:"offset"`
}

// ReportGameReviewRequest reports a long review (one report per person per
// review; a repeat report returns the existing record).
type ReportGameReviewRequest struct {
	Id       string `path:"id"`
	ReviewId int64  `path:"reviewId"`
	Reason   string `json:"reason"`
}

// VoteGameReviewRequest is a helpful vote on a long review (POST = vote /
// unvote, distinguished by method; path reviewId is the review id).
type VoteGameReviewRequest struct {
	Id       string `path:"id"`
	ReviewId int64  `path:"reviewId"`
}

// VoteGameReviewResponse is the vote result (Voted reflects whether currently
// voted; Votes is the latest count).
type VoteGameReviewResponse struct {
	ReviewId int64 `json:"review_id"`
	Votes    int64 `json:"votes"`
	Voted    bool  `json:"voted"`
}

type ReportGameReviewResponse struct {
	Id      int64 `json:"id"`
	Created bool  `json:"created"`
}

// ReplyGameReviewRequest is the developer reply to a long review (partners
// limited to their own games; overwrite-style update).
type ReplyGameReviewRequest struct {
	Id       string `path:"id"`
	ReviewId int64  `path:"reviewId"`
	Content  string `json:"content"`
}

// ListReviewReportsRequest queries the admin report queue (empty status = all).
type ListReviewReportsRequest struct {
	Status string `form:"status,optional"`
	Limit  int64  `form:"limit,default=20"`
	Offset int64  `form:"offset,default=0"`
}

// ReviewReportView is a report record (admin view).
type ReviewReportView struct {
	Id         int64  `json:"id"`
	ReviewId   int64  `json:"review_id"`
	GameId     string `json:"game_id"`
	ReporterId int64  `json:"reporter_id"`
	Reason     string `json:"reason"`
	Status     string `json:"status"`
	HandledBy  int64  `json:"handled_by"`
	CreatedAt  string `json:"created_at"`
	HandledAt  string `json:"handled_at"`
}

type ReviewReportsListResponse struct {
	Items []ReviewReportView `json:"items"`
	Total int                `json:"total"`
}

// HandleReviewReportRequest disposes of a report: dismiss rejects it (the review
// stays), remove deletes the review (other pending reports on the same review
// are closed together).
type HandleReviewReportRequest struct {
	Id     int64  `path:"id"`
	Action string `json:"action"`
}

// RestoreReviewRequest restores a removed review (admin side, path id).
type RestoreReviewRequest struct {
	Id int64 `path:"id"`
}

// ==================== GP-401 favorite games (F05) ====================

// FavoriteGameResponse is the favorite result (idempotent re-favorite returns
// created=false).
type FavoriteGameResponse struct {
	GameId  string `json:"game_id"`
	Created bool   `json:"created"`
}

// FavoriteItemView is one of my favorites (the snapshot at favorite time is not
// kept; the game's current state including status is read back).
type FavoriteItemView struct {
	Game        Game   `json:"game"`
	FavoritedAt string `json:"favorited_at"`
}

type MyFavoritesResponse struct {
	Items []FavoriteItemView `json:"items"`
}

// ==================== GP-403 single-tier channel promotion (F22) ====================
// Scope boundary: single-tier attribution only (channel → user), no multi-level
// agency — the channel table has no parent_id column, so agency tiers are not
// introduced by this task by default.

// PromoChannelView is the channel registration view (omits undefined fields to
// avoid leaking internal implementation).
type PromoChannelView struct {
	Id                     int64  `json:"id"`
	Code                   string `json:"code"`
	Name                   string `json:"name"`
	AttributionWindowHours int64  `json:"attribution_window_hours"`
	Status                 string `json:"status"`
	CreatedAt              string `json:"created_at"`
	UpdatedAt              string `json:"updated_at"`
}

type PromoChannelListResponse struct {
	Items []PromoChannelView `json:"items"`
	Total int                `json:"total"`
}

// CreatePromoChannelRequest registers a channel: code is the channel identifier
// (promotion link ?channel=<code>), globally unique; window_hours is the
// attribution window in hours, default 72 (validated 0-720 on the logic side;
// explicit 0 = expires immediately, attribution disabled).
type CreatePromoChannelRequest struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	WindowHours int64  `json:"window_hours,optional,default=72"`
}

// UpdatePromoChannelRequest changes a channel (PATCH): rename and/or change the
// attribution window; changing the window does not retroactively alter existing
// clicks (historical settlement is unchanged, only later new clicks are affected).
type UpdatePromoChannelRequest struct {
	Id          int64  `path:"id"`
	Name        string `json:"name,optional"`
	WindowHours int64  `json:"window_hours,optional"`
}

// SetPromoChannelStatusRequest enables/disables a channel (disabled channel
// links no longer count clicks).
type SetPromoChannelStatusRequest struct {
	Id     int64  `path:"id"`
	Status string `json:"status"`
}

// PromoChannelStatsResponse is the channel package/channel effect counters
// (clicks / downloads / attributed users).
type PromoChannelStatsResponse struct {
	Channel         string `json:"channel"`
	Clicks          int64  `json:"clicks"`
	Downloads       int64  `json:"downloads"`
	AttributedUsers int64  `json:"attributed_users"`
}

// ResolvePromoLinkRequest resolves a promotion link landing: channel is the
// channel identifier, click_id is generated by the client (replay idempotent),
// game_id lets the download side associate the game.
type ResolvePromoLinkRequest struct {
	Channel string `form:"channel"`
	ClickId string `form:"click_id"`
	GameId  string `form:"game_id,optional"`
}

// ResolvePromoLinkResponse is the resolve result: a valid channel returns the
// window in seconds (clients may use it to show expiry outside the window);
// invalid/disabled channels return 404 (whether to leak channel existence is
// decided by logic).
type ResolvePromoLinkResponse struct {
	Channel    string `json:"channel"`
	ClickId    string `json:"click_id"`
	WindowSecs int64  `json:"window_secs"`
}

// PromoLinkResolveResponse is the S2S resolve (user-service carries click_id at
// registration): returns the channel identifier and whether the registration is
// inside the attribution window (registration time vs click time).
type PromoLinkResolveResponse struct {
	Channel     string `json:"channel"`
	ChannelId   int64  `json:"channel_id"`
	ClickedAt   string `json:"clicked_at"`
	WindowHours int64  `json:"window_hours"`
	InWindow    bool   `json:"in_window"`
}

// PromoDownloadClickRequest registers a channel-package download (channel
// package tracking counter).
type PromoDownloadClickRequest struct {
	Channel string `form:"channel"`
	GameId  string `form:"game_id,optional"`
}

// PromoChannelListRequest is the paginated channel list query (admin side).
type PromoChannelListRequest struct {
	Limit  int64 `form:"limit,default=20"`
	Offset int64 `form:"offset,default=0"`
}

// PromoDownloadClickResponse is the channel-package download registration result
// (counting failures do not block; always 200).
type PromoDownloadClickResponse struct{}

// ChannelStatsRequest is the channel effect counter query: code is the channel
// identifier (path), from/to are an optional time range (RFC3339 or YYYY-MM-DD,
// empty = no lower/upper bound).
type ChannelStatsRequest struct {
	Code string `path:"code"`
	From string `form:"from,optional"`
	To   string `form:"to,optional"`
}

// ResolveClickRequest is the S2S attribution resolve request (carried by
// user-service at registration): click_id is the promotion click identifier,
// registered_at is the registration time, user_id is the registered user.
type ResolveClickRequest struct {
	ClickId      string `json:"click_id"`
	RegisteredAt string `json:"registered_at"`
	UserID       int64  `json:"user_id,optional"`
}
