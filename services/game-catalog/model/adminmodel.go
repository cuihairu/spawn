package model

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Platform roles (GP-103 least-privilege model, see docs/zh/architecture/courier-integration-design.md §4).
// player is the default: platform accounts without a role binding are treated as player.
const (
	RolePlatformAdmin = "platform_admin"
	RoleOperator      = "operator"
	RolePartner       = "partner"
	RolePlayer        = "player"
)

// Partner/ownership/review-submission statuses.
const (
	PartnerActive    = "active"
	PartnerSuspended = "suspended"

	OwnershipActive  = "active"
	OwnershipRevoked = "revoked"

	ReviewPending = "pending"
	ReviewApprove = "approve"
	ReviewReject  = "reject"

	VersionStatusDraft     = "draft"
	VersionStatusPending   = "pending"
	VersionStatusApproved  = "approved"
	VersionStatusRejected  = "rejected"
	VersionStatusPublished = "published"
	VersionStatusRevoked   = "revoked"

	// Server statuses (GP-201): open = joinable/rechargeable, maintenance = under
	// maintenance, closed = offline (hidden on the player side, visible only in the
	// partner console, recharge reconciliation records kept).
	ServerStatusOpen        = "open"
	ServerStatusMaintenance = "maintenance"
	ServerStatusClosed      = "closed"
)

var (
	ErrPartnerNotFound      = errors.New("partner not found")
	ErrReviewNotFound       = errors.New("review not found")
	ErrVersionNotFound      = errors.New("version not found")
	ErrVersionPackageLocked = errors.New("version package locked")
	ErrOwnershipMissing     = errors.New("game ownership missing")
	ErrServerNotFound       = errors.New("server not found")
	ErrReservationNotFound  = errors.New("reservation not found")

	// GP-401 player reviews (UserReview, distinct from submission GameReview)
	ErrUserReviewNotFound   = errors.New("user review not found")
	ErrUserReviewExists     = errors.New("user review already exists")
	ErrReviewReportNotFound = errors.New("review report not found")

	// GP-403 single-level channel promotion (F22): channel identifiers and promo clicks
	ErrPromoChannelNotFound = errors.New("promo channel not found")
	ErrPromoClickNotFound   = errors.New("promo click not found")
)

// Partner partner entity (F11): minimal manual review first; online contracting may come later.
type Partner struct {
	Id           int64  `json:"id"`
	Name         string `json:"name"`
	ContactEmail string `json:"contact_email"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
}

// RoleBinding platform account role binding (user-service account id → platform role).
// The partner role additionally binds the owning partner entity (partner_id) to scope access by partner.
type RoleBinding struct {
	UserId    int64  `json:"user_id"`
	Role      string `json:"role"`
	PartnerId int64  `json:"partner_id"`
	UpdatedAt string `json:"updated_at"`
}

// GameOwnership game ownership and grant record: partners only reach their own games.
type GameOwnership struct {
	GameId    string `json:"game_id"`
	PartnerId int64  `json:"partner_id"`
	GrantedBy int64  `json:"granted_by"`
	GrantedAt string `json:"granted_at"`
	Status    string `json:"status"`
}

// GameReview review submission record (shared by profile/version; empty version_id means a profile submission).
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

// GameVersion game version / channel package record (GP-104): package name, versionCode, signing
// fingerprint, size, hash, storage URL; the version field doubles as the versionName display name.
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
}

// GameServer game server (GP-201 server catalog): maintained by partners; players publicly read
// open servers; also serves as the recharge target (recharge locates a server by game_id + server_id).
type GameServer struct {
	Id     int64  `json:"id"`
	GameId string `json:"game_id"`
	Name   string `json:"name"`
	Region string `json:"region"`
	Status string `json:"status"`
	Sort   int64  `json:"sort"`
	// GP-306 server launch plan: scheduled open time (RFC3339; empty = unscheduled), used by the launch list display.
	PlannedOpenAt string `json:"planned_open_at"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// ServerReservation server launch reservation (GP-306 F21): UNIQUE(server_id,user_id) idempotency;
// once notified_at is set the launch reminder is not resent (reminder sent only once).
type ServerReservation struct {
	Id         int64  `json:"id"`
	GameId     string `json:"game_id"`
	ServerId   int64  `json:"server_id"`
	UserId     int64  `json:"user_id"`
	NotifiedAt string `json:"notified_at"`
	CreatedAt  string `json:"created_at"`
}

// AuditLog operation audit (design §4: binding/mapping/capability changes are all audited).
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

// AdminStore ops admin data access (MySQL/SQLite dual driver).
type AdminStore interface {
	CreateAdminTables() error

	GetRole(userId int64) (string, error)
	GetRoleWithPartner(userId int64) (string, int64, error)
	SetRole(userId int64, role string, partnerId int64) error

	CreatePartner(name, contactEmail string) (*Partner, error)
	GetPartner(id int64) (*Partner, error)
	ListPartners() ([]*Partner, error)
	SetPartnerStatus(id int64, status string) (*Partner, error)

	AssignOwnership(gameId string, partnerId, grantedBy int64) (*GameOwnership, error)
	GetOwnership(gameId string) (*GameOwnership, error)
	ListGamesByPartner(partnerId int64) ([]string, error)

	SubmitReview(gameId, versionId string, submittedBy int64) (*GameReview, error)
	GetReview(id int64) (*GameReview, error)
	DecideReview(id, reviewerId int64, decision, reason string) (*GameReview, error)
	ListReviews(status string, limit, offset int) ([]*GameReview, int, error)

	CreateVersion(v *GameVersion) (*GameVersion, error)
	GetVersion(id string) (*GameVersion, error)
	ListVersionsByGame(gameId string) ([]*GameVersion, error)
	SetVersionStatus(id, status, reason string) (*GameVersion, error)
	// GP-104 publish/revoke: publishing rejects a channel package with a lower version_code than the published one.
	PublishVersion(id string) (*GameVersion, error)
	RevokeVersion(id string) (*GameVersion, error)
	// GP-105 package hosting: after upload backfill hash/size/storage URL; fetch the currently published version.
	UpdateVersionPackage(id, hash string, sizeBytes int64, storageUrl string) (*GameVersion, error)
	GetLatestPublishedVersion(gameId string) (*GameVersion, error)

	// GP-201 server catalog / recharge target: maintained by partners, publicly readable by players (closed hidden).
	CreateGameServer(gameId string, s *GameServer) (*GameServer, error)
	GetGameServer(id int64) (*GameServer, error)
	ListGameServers(gameId string, includeClosed bool) ([]*GameServer, error)
	UpdateGameServer(s *GameServer) (*GameServer, error)

	// GP-306 server launch plan and reservations: reservation idempotent (UNIQUE(server_id,user_id)),
	// cancellation idempotent; launch reminder sent only once (notified_at set), per-game deduplicated
	// audience for version/activity notifications; the scheduled scan auto-opens servers when due
	// (conditional UPDATE, idempotent, no partner manual PATCH needed).
	ReserveServer(r *ServerReservation) (*ServerReservation, bool, error)
	ListScheduledServers(limit int) ([]*GameServer, error)
	OpenServerIfDue(id int64, currentStatus, plannedOpenAt string) (bool, error)
	GetReservation(serverId, userId int64) (*ServerReservation, error)
	CancelReservation(serverId, userId int64) error
	ListMyReservations(userId int64, limit int) ([]*ServerReservation, error)
	ListReservationUsersByGame(gameId string, limit int) ([]int64, error)
	ListUnnotifiedReservations(serverId int64) ([]*ServerReservation, error)
	MarkReservationsNotified(serverId int64) error

	// GP-401 game reviews (F04): rating upsert-style (one rating per game per user), one review
	// per game per user (UNIQUE idempotency semantics), one report per reviewer per review,
	// single official developer reply.
	UpsertUserRating(gameId string, userId int64, rating int) error
	GetRatingSummary(gameId string) (*RatingSummary, error)
	GetUserRating(gameId string, userId int64) (int, error)
	CreateUserReview(r *UserReview) (*UserReview, error)
	GetUserReview(id int64) (*UserReview, error)
	ListUserReviewsByGame(gameId string, limit, offset int, byVotes bool) ([]*UserReview, int, error)
	// VoteReview helpful votes on reviews (one vote per user per review, idempotent: a repeat
	// vote keeps the count and still returns the latest count); unknown/removed/off-game
	// reviews return ErrUserReviewNotFound.
	VoteReview(gameId string, reviewId, userId int64) (int64, error)
	// UnvoteReview removes a helpful vote (idempotent when not voted: deletes 0 rows, returns the latest count).
	UnvoteReview(gameId string, reviewId, userId int64) (int64, error)
	UpdateUserReview(id int64, content string) (*UserReview, error)
	// DeleteUserReview soft delete (deleted_at set, hidden publicly, content kept);
	// RestoreUserReview restores a removed review (returns whether a removed record was hit).
	DeleteUserReview(id int64) error
	RestoreUserReview(id int64) (bool, error)
	UpsertDevReply(id, by int64, content string) (*UserReview, error)
	CreateReviewReport(r *ReviewReport) (*ReviewReport, bool, error)
	GetReviewReport(id int64) (*ReviewReport, error)
	ListReviewReports(status string, limit, offset int) ([]*ReviewReport, int, error)
	DecideReviewReportIfPending(id, handledBy int64, status string) (bool, error)
	ResolvePendingReportsForReview(reviewId, handledBy int64) error
	ListPendingReportersByReview(reviewId int64) ([]int64, error)

	// GP-401 favorite games (F05): favoriting idempotent; the favorite audience is the launch notification audience.
	AddFavorite(gameId string, userId int64) (*GameFavorite, bool, error)
	RemoveFavorite(gameId string, userId int64) error
	ListMyFavorites(userId int64, limit int) ([]*GameFavorite, error)
	ListFavoriteUsersByGame(gameId string, limit int) ([]int64, error)

	// GP-403 single-level channel promotion (F22): channel registration, promo clicks, and attribution counts.
	CreatePromoChannel(code, name string, windowHours int64) (*PromoChannel, error)
	GetPromoChannel(id int64) (*PromoChannel, error)
	GetPromoChannelByCode(code string) (*PromoChannel, error)
	ListPromoChannels(limit, offset int) ([]*PromoChannel, error)
	UpdatePromoChannel(id int64, name string, windowHours int64) (*PromoChannel, error)
	SetPromoChannelStatus(id int64, status string) (*PromoChannel, error)
	RecordPromoClick(clickId string, ch *PromoChannel, kind, gameId, now string) (*PromoClick, error)
	GetPromoClick(clickId string) (*PromoClick, error)
	MarkClickAttributed(clickId string, userId int64) (bool, error)
	ChannelStats(channelCode, from, to string) (*ChannelStats, error)
	PrunePromoClicks(cutoff string, maxRows int64) (int64, error)

	WriteAudit(entry *AuditLog) error
	ListAuditLogs(resourceType string, limit, offset int) ([]*AuditLog, int, error)
}

var _ AdminStore = (*AdminModel)(nil)

// AdminModel ops admin model; role lookups go by primary key, the minimal implementation keeps no cache.
type AdminModel struct {
	db *sql.DB
}

// NewAdminModel creates the ops admin model.
func NewAdminModel(db *sql.DB) *AdminModel {
	return &AdminModel{db: db}
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// CreateAdminTables creates the admin tables (idempotent); tries the SQLite dialect first, falls back to MySQL.
func (m *AdminModel) CreateAdminTables() error {
	tables := []struct{ sqlite, mysql string }{
		{
			`CREATE TABLE IF NOT EXISTS partners (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name VARCHAR(128) NOT NULL,
				contact_email VARCHAR(128) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'active',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS partners (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				name VARCHAR(128) NOT NULL,
				contact_email VARCHAR(128) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'active',
				created_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS platform_roles (
				user_id INTEGER PRIMARY KEY,
				role VARCHAR(32) NOT NULL,
				partner_id INTEGER NOT NULL DEFAULT 0,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS platform_roles (
				user_id BIGINT PRIMARY KEY,
				role VARCHAR(32) NOT NULL,
				partner_id BIGINT NOT NULL DEFAULT 0,
				updated_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS game_ownership (
				game_id VARCHAR(64) PRIMARY KEY,
				partner_id INTEGER NOT NULL,
				granted_by INTEGER NOT NULL DEFAULT 0,
				granted_at VARCHAR(32) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'active'
			)`,
			`CREATE TABLE IF NOT EXISTS game_ownership (
				game_id VARCHAR(64) PRIMARY KEY,
				partner_id BIGINT NOT NULL,
				granted_by BIGINT NOT NULL DEFAULT 0,
				granted_at VARCHAR(32) NOT NULL,
				status VARCHAR(16) NOT NULL DEFAULT 'active',
				KEY idx_ownership_partner (partner_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS game_reviews (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				game_id VARCHAR(64) NOT NULL,
				version_id VARCHAR(64) NOT NULL DEFAULT '',
				submitted_by INTEGER NOT NULL DEFAULT 0,
				submitted_at VARCHAR(32) NOT NULL,
				status VARCHAR(16) NOT NULL,
				reviewer_id INTEGER NOT NULL DEFAULT 0,
				review_reason VARCHAR(1024) NOT NULL DEFAULT '',
				reviewed_at VARCHAR(32) NOT NULL DEFAULT ''
			)`,
			`CREATE TABLE IF NOT EXISTS game_reviews (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				version_id VARCHAR(64) NOT NULL DEFAULT '',
				submitted_by BIGINT NOT NULL DEFAULT 0,
				submitted_at VARCHAR(32) NOT NULL,
				status VARCHAR(16) NOT NULL,
				reviewer_id BIGINT NOT NULL DEFAULT 0,
				review_reason VARCHAR(1024) NOT NULL DEFAULT '',
				reviewed_at VARCHAR(32) NOT NULL DEFAULT '',
				KEY idx_reviews_status (status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS game_versions (
				id VARCHAR(64) PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				version VARCHAR(64) NOT NULL,
				changelog VARCHAR(2048) NOT NULL DEFAULT '',
				package_name VARCHAR(128) NOT NULL DEFAULT '',
				version_code INTEGER NOT NULL DEFAULT 0,
				sign_fingerprint VARCHAR(256) NOT NULL DEFAULT '',
				size_bytes INTEGER NOT NULL DEFAULT 0,
				hash VARCHAR(128) NOT NULL DEFAULT '',
				storage_url VARCHAR(512) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				review_reason VARCHAR(1024) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS game_versions (
				id VARCHAR(64) PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				version VARCHAR(64) NOT NULL,
				changelog VARCHAR(2048) NOT NULL DEFAULT '',
				package_name VARCHAR(128) NOT NULL DEFAULT '',
				version_code BIGINT NOT NULL DEFAULT 0,
				sign_fingerprint VARCHAR(256) NOT NULL DEFAULT '',
				size_bytes BIGINT NOT NULL DEFAULT 0,
				hash VARCHAR(128) NOT NULL DEFAULT '',
				storage_url VARCHAR(512) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'draft',
				review_reason VARCHAR(1024) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				KEY idx_versions_game (game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS game_servers (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				game_id VARCHAR(64) NOT NULL,
				name VARCHAR(128) NOT NULL,
				region VARCHAR(64) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'open',
				sort INTEGER NOT NULL DEFAULT 0,
				planned_open_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS game_servers (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				name VARCHAR(128) NOT NULL,
				region VARCHAR(64) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'open',
				sort BIGINT NOT NULL DEFAULT 0,
				planned_open_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				KEY idx_servers_game (game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-306 server launch reservations: UNIQUE(server_id,user_id) idempotency anchor, duplicate reservations return the existing row
			`CREATE TABLE IF NOT EXISTS server_reservations (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				game_id VARCHAR(64) NOT NULL,
				server_id INTEGER NOT NULL,
				user_id INTEGER NOT NULL,
				notified_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				UNIQUE (server_id, user_id)
			)`,
			`CREATE TABLE IF NOT EXISTS server_reservations (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				server_id BIGINT NOT NULL,
				user_id BIGINT NOT NULL,
				notified_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uq_reservation_server_user (server_id, user_id),
				KEY idx_reservations_game (game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-401 player ratings (F04): 1-5 stars, one rating per game per user (composite-key upsert)
			`CREATE TABLE IF NOT EXISTS game_ratings (
				game_id VARCHAR(64) NOT NULL,
				user_id INTEGER NOT NULL,
				rating INTEGER NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				PRIMARY KEY (game_id, user_id)
			)`,
			`CREATE TABLE IF NOT EXISTS game_ratings (
				game_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				rating INTEGER NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				PRIMARY KEY (game_id, user_id),
				KEY idx_ratings_game (game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-401 player reviews (F04): one review per game per user (UNIQUE 409 idempotency semantics),
			// single developer reply in a column (official reply upsert-style)
			`CREATE TABLE IF NOT EXISTS game_user_reviews (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				game_id VARCHAR(64) NOT NULL,
				user_id INTEGER NOT NULL,
				content VARCHAR(4000) NOT NULL,
				dev_reply VARCHAR(2000) NOT NULL DEFAULT '',
				dev_reply_by INTEGER NOT NULL DEFAULT 0,
				dev_reply_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				deleted_at VARCHAR(32) NOT NULL DEFAULT '',
				UNIQUE (game_id, user_id)
			)`,
			`CREATE TABLE IF NOT EXISTS game_user_reviews (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				game_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				content VARCHAR(4000) NOT NULL,
				dev_reply VARCHAR(2000) NOT NULL DEFAULT '',
				dev_reply_by BIGINT NOT NULL DEFAULT 0,
				dev_reply_at VARCHAR(32) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				deleted_at VARCHAR(32) NOT NULL DEFAULT '',
				UNIQUE KEY uq_user_review_game_user (game_id, user_id),
				KEY idx_user_reviews_game (game_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-401 review reports (F04): UNIQUE(reporter_id,review_id), one report per reviewer per review
			`CREATE TABLE IF NOT EXISTS review_reports (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				review_id INTEGER NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				reporter_id INTEGER NOT NULL,
				reason VARCHAR(1024) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'pending',
				handled_by INTEGER NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				handled_at VARCHAR(32) NOT NULL DEFAULT '',
				UNIQUE (reporter_id, review_id)
			)`,
			`CREATE TABLE IF NOT EXISTS review_reports (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				review_id BIGINT NOT NULL,
				game_id VARCHAR(64) NOT NULL,
				reporter_id BIGINT NOT NULL,
				reason VARCHAR(1024) NOT NULL DEFAULT '',
				status VARCHAR(16) NOT NULL DEFAULT 'pending',
				handled_by BIGINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL,
				handled_at VARCHAR(32) NOT NULL DEFAULT '',
				UNIQUE KEY uq_review_report_reporter_review (reporter_id, review_id),
				KEY idx_review_reports_status (status)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-401 favorite games (F05): composite primary key idempotency; favorite audience is the launch notification audience
			`CREATE TABLE IF NOT EXISTS game_favorites (
				game_id VARCHAR(64) NOT NULL,
				user_id INTEGER NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				PRIMARY KEY (game_id, user_id)
			)`,
			`CREATE TABLE IF NOT EXISTS game_favorites (
				game_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				PRIMARY KEY (game_id, user_id),
				KEY idx_favorites_user (user_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-401 review helpful votes (F04): one vote per user per review (composite primary key
			// idempotency, no redundant vote-count column — counts are derived from a COUNT on this
			// table, drift-free by construction; vote-count sorting uses a correlated subquery).
			// Votes survive a review soft delete (restoring the review restores the count).
			`CREATE TABLE IF NOT EXISTS review_votes (
				review_id INTEGER NOT NULL,
				user_id INTEGER NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				PRIMARY KEY (review_id, user_id)
			)`,
			`CREATE TABLE IF NOT EXISTS review_votes (
				review_id BIGINT NOT NULL,
				user_id BIGINT NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				PRIMARY KEY (review_id, user_id),
				KEY idx_review_votes_review (review_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-403 promo channels (F22): single-level channels (no parent_id, multi-level agents out
			// of scope for v1), code is the channel identifier (promo link ?channel=<code>), attribution
			// window in hours, status active/disabled; disabled links stop counting clicks and attribution
			`CREATE TABLE IF NOT EXISTS promo_channels (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				code VARCHAR(64) NOT NULL,
				name VARCHAR(128) NOT NULL,
				attribution_window_hours INTEGER NOT NULL DEFAULT 72,
				status VARCHAR(16) NOT NULL DEFAULT 'active',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE (code)
			)`,
			`CREATE TABLE IF NOT EXISTS promo_channels (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				code VARCHAR(64) NOT NULL,
				name VARCHAR(128) NOT NULL,
				attribution_window_hours INT NOT NULL DEFAULT 72,
				status VARCHAR(16) NOT NULL DEFAULT 'active',
				created_at VARCHAR(32) NOT NULL,
				updated_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uq_promo_channels_code (code)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			// GP-403 promo clicks (F22): every click lands one row (attribution-window settlement
			// evidence); click_id is unique and carried by the register callback; channel package
			// tracking: every download also records one row with the channel field
			`CREATE TABLE IF NOT EXISTS promo_clicks (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				click_id VARCHAR(64) NOT NULL,
				channel_id INTEGER NOT NULL,
				channel VARCHAR(64) NOT NULL DEFAULT '',
				user_id INTEGER NOT NULL DEFAULT 0,
				kind VARCHAR(16) NOT NULL DEFAULT 'click',
				game_id VARCHAR(64) NOT NULL DEFAULT '',
				occurred_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE (click_id)
			)`,
			`CREATE TABLE IF NOT EXISTS promo_clicks (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				click_id VARCHAR(64) NOT NULL,
				channel_id INTEGER NOT NULL,
				channel VARCHAR(64) NOT NULL DEFAULT '',
				user_id BIGINT NOT NULL DEFAULT 0,
				kind VARCHAR(16) NOT NULL DEFAULT 'click',
				game_id VARCHAR(64) NOT NULL DEFAULT '',
				occurred_at VARCHAR(32) NOT NULL,
				created_at VARCHAR(32) NOT NULL,
				UNIQUE KEY uq_promo_clicks_click_id (click_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
		{
			`CREATE TABLE IF NOT EXISTS audit_logs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				actor_id INTEGER NOT NULL DEFAULT 0,
				actor_role VARCHAR(32) NOT NULL DEFAULT '',
				action VARCHAR(64) NOT NULL,
				resource_type VARCHAR(32) NOT NULL,
				resource_id VARCHAR(64) NOT NULL DEFAULT '',
				before_json TEXT NOT NULL DEFAULT '',
				after_json TEXT NOT NULL DEFAULT '',
				ip VARCHAR(64) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			)`,
			`CREATE TABLE IF NOT EXISTS audit_logs (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				actor_id BIGINT NOT NULL DEFAULT 0,
				actor_role VARCHAR(32) NOT NULL DEFAULT '',
				action VARCHAR(64) NOT NULL,
				resource_type VARCHAR(32) NOT NULL,
				resource_id VARCHAR(64) NOT NULL DEFAULT '',
				before_json TEXT NOT NULL,
				after_json TEXT NOT NULL,
				ip VARCHAR(64) NOT NULL DEFAULT '',
				created_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		},
	}
	for _, t := range tables {
		if _, err := m.db.Exec(t.sqlite); err != nil {
			if _, err2 := m.db.Exec(t.mysql); err2 != nil {
				return fmt.Errorf("failed to create admin tables (tried both SQLite and MySQL forms): %w", err2)
			}
		}
	}
	// Existing databases lack the GP-104 channel package columns on game_versions: backfill idempotently (SQLite PRAGMA → MySQL SHOW COLUMNS).
	if err := m.migrateVersionColumns(); err != nil {
		return err
	}
	// GP-306 launch plan column: backfill planned_open_at on existing game_servers tables (idempotent)
	if err := m.migrateServerColumns(); err != nil {
		return err
	}
	// GP-401 soft-delete column: backfill deleted_at on existing game_user_reviews tables (idempotent)
	return m.migrateUserReviewColumns()
}

// serverMigrateColumns columns to backfill on existing game_servers tables (shared by migration and definition, order-independent).
var serverMigrateColumns = []struct{ name, ddl string }{
	{name: "planned_open_at", ddl: "VARCHAR(32) NOT NULL DEFAULT ''"},
}

// migrateServerColumns backfills GP-306 columns on existing game_servers tables (idempotent,
// ALTER only when missing; enumerated via SQLite PRAGMA / MySQL SHOW COLUMNS, skipped without
// blocking when enumeration is unavailable).
func (m *AdminModel) migrateServerColumns() error {
	existing := map[string]bool{}
	if rows, err := m.db.Query(`PRAGMA table_info(game_servers)`); err == nil {
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
				existing[name] = true
			}
		}
		rows.Close()
	} else {
		// MySQL: SHOW COLUMNS
		rows, err2 := m.db.Query(`SHOW COLUMNS FROM game_servers`)
		if err2 != nil {
			return nil // skip migration when column info cannot be enumerated (does not block startup)
		}
		for rows.Next() {
			var field, ctype, nullb, key, extra string
			var dflt sql.NullString
			if err := rows.Scan(&field, &ctype, &nullb, &key, &dflt, &extra); err == nil {
				existing[field] = true
			}
		}
		rows.Close()
	}
	for _, c := range serverMigrateColumns {
		if existing[c.name] {
			continue
		}
		if _, err := m.db.Exec(
			`ALTER TABLE game_servers ADD COLUMN ` + c.name + ` ` + c.ddl); err != nil {
			// column already exists (concurrent creation) or dialect difference: ignore it, do not block
			continue
		}
	}
	return nil
}

// columnDef column-to-backfill definition (name + same-shaped DDL for both dialects).
type columnDef struct{ name, ddl string }

// addMissingColumns backfills missing columns on an existing table (idempotent, ALTER only when
// missing; enumerated via SQLite PRAGMA table_info → MySQL SHOW COLUMNS, skipped without
// blocking startup when enumeration is unavailable).
func (m *AdminModel) addMissingColumns(table string, cols []columnDef) error {
	existing := map[string]bool{}
	if rows, err := m.db.Query(`PRAGMA table_info(` + table + `)`); err == nil {
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
				existing[name] = true
			}
		}
		rows.Close()
	} else {
		rows, err2 := m.db.Query(`SHOW COLUMNS FROM ` + table)
		if err2 != nil {
			return nil // skip migration when column info cannot be enumerated (does not block startup)
		}
		for rows.Next() {
			var field, ctype, nullb, key, extra string
			var dflt sql.NullString
			if err := rows.Scan(&field, &ctype, &nullb, &key, &dflt, &extra); err == nil {
				existing[field] = true
			}
		}
		rows.Close()
	}
	for _, c := range cols {
		if existing[c.name] {
			continue
		}
		if _, err := m.db.Exec(
			`ALTER TABLE ` + table + ` ADD COLUMN ` + c.name + ` ` + c.ddl); err != nil {
			// column already exists (concurrent creation) or dialect difference: ignore it, do not block
			continue
		}
	}
	return nil
}

// userReviewMigrateColumns columns to backfill on existing game_user_reviews (GP-401 soft delete).
var userReviewMigrateColumns = []columnDef{
	{"deleted_at", "VARCHAR(32) NOT NULL DEFAULT ''"},
}

// migrateUserReviewColumns backfills the GP-401 soft-delete column on existing game_user_reviews
// tables (idempotent, ALTER only when missing).
func (m *AdminModel) migrateUserReviewColumns() error {
	return m.addMissingColumns("game_user_reviews", userReviewMigrateColumns)
}

// versionColumns channel package columns (definition shared by migration and scan; order matches the trailing SELECT columns).
var versionColumns = []struct{ name, ddl string }{
	{"package_name", "VARCHAR(128) NOT NULL DEFAULT ''"},
	{"version_code", "INTEGER NOT NULL DEFAULT 0"},
	{"sign_fingerprint", "VARCHAR(256) NOT NULL DEFAULT ''"},
	{"size_bytes", "INTEGER NOT NULL DEFAULT 0"},
	{"hash", "VARCHAR(128) NOT NULL DEFAULT ''"},
	{"storage_url", "VARCHAR(512) NOT NULL DEFAULT ''"},
}

// migrateVersionColumns backfills GP-104 columns on existing game_versions tables (idempotent, ALTER only when missing).
func (m *AdminModel) migrateVersionColumns() error {
	existing := map[string]bool{}
	if rows, err := m.db.Query(`PRAGMA table_info(game_versions)`); err == nil {
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
				existing[name] = true
			}
		}
		rows.Close()
	} else {
		// MySQL: SHOW COLUMNS
		rows, err2 := m.db.Query(`SHOW COLUMNS FROM game_versions`)
		if err2 != nil {
			return nil // skip migration when column info cannot be enumerated (does not block startup)
		}
		for rows.Next() {
			var field, ctype, nullb, key, extra string
			var dflt sql.NullString
			if err := rows.Scan(&field, &ctype, &nullb, &key, &dflt, &extra); err == nil {
				existing[field] = true
			}
		}
		rows.Close()
	}
	for _, c := range versionColumns {
		if existing[c.name] {
			continue
		}
		ddl := c.ddl
		if strings.HasPrefix(ddl, "INTEGER") {
			ddl = "BIGINT" + strings.TrimPrefix(ddl, "INTEGER")
		}
		if _, err := m.db.Exec(
			`ALTER TABLE game_versions ADD COLUMN ` + c.name + ` ` + ddl); err != nil {
			// column already exists (concurrent creation) or dialect difference: ignore it, do not block
			continue
		}
	}
	return nil
}

// ---- roles ----

// GetRole looks up an account role; returns player when unbound (default role, no error).
func (m *AdminModel) GetRole(userId int64) (string, error) {
	role, _, err := m.GetRoleWithPartner(userId)
	return role, err
}

// GetRoleWithPartner looks up the role and owning partner (partner_id; 0 for non-partner roles).
func (m *AdminModel) GetRoleWithPartner(userId int64) (string, int64, error) {
	var role string
	var partnerID int64
	err := m.db.QueryRow(
		`SELECT role, partner_id FROM platform_roles WHERE user_id = ?`, userId).
		Scan(&role, &partnerID)
	if err == sql.ErrNoRows {
		return RolePlayer, 0, nil
	}
	if err != nil {
		return "", 0, fmt.Errorf("failed to query role: %w", err)
	}
	if !validRole(role) {
		return RolePlayer, 0, nil
	}
	return role, partnerID, nil
}

// SetRole binds/updates an account role (upsert; partnerId used only for the partner role).
func (m *AdminModel) SetRole(userId int64, role string, partnerId int64) error {
	if !validRole(role) {
		return fmt.Errorf("invalid role: %s", role)
	}
	if role != RolePartner {
		partnerId = 0
	}
	if _, err := m.db.Exec(
		`INSERT INTO platform_roles (user_id, role, partner_id, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE role = VALUES(role), partner_id = VALUES(partner_id),
			updated_at = VALUES(updated_at)`,
		userId, role, partnerId, nowUTC()); err != nil {
		// SQLite has no ON DUPLICATE KEY, fall back to INSERT OR REPLACE
		if _, err2 := m.db.Exec(
			`INSERT OR REPLACE INTO platform_roles (user_id, role, partner_id, updated_at) VALUES (?, ?, ?, ?)`,
			userId, role, partnerId, nowUTC()); err2 != nil {
			return fmt.Errorf("failed to write role binding: %w", err2)
		}
	}
	return nil
}

func validRole(role string) bool {
	switch role {
	case RolePlatformAdmin, RoleOperator, RolePartner, RolePlayer:
		return true
	}
	return false
}

// ---- partners ----

func (m *AdminModel) CreatePartner(name, contactEmail string) (*Partner, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("partner name is required")
	}
	res, err := m.db.Exec(
		`INSERT INTO partners (name, contact_email, status, created_at) VALUES (?, ?, ?, ?)`,
		name, strings.TrimSpace(contactEmail), PartnerActive, nowUTC())
	if err != nil {
		return nil, fmt.Errorf("failed to create partner: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to read partner id: %w", err)
	}
	return m.GetPartner(id)
}

func (m *AdminModel) GetPartner(id int64) (*Partner, error) {
	p := &Partner{}
	err := m.db.QueryRow(
		`SELECT id, name, contact_email, status, created_at FROM partners WHERE id = ?`, id).
		Scan(&p.Id, &p.Name, &p.ContactEmail, &p.Status, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrPartnerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query partner: %w", err)
	}
	return p, nil
}

func (m *AdminModel) ListPartners() ([]*Partner, error) {
	rows, err := m.db.Query(`SELECT id, name, contact_email, status, created_at FROM partners ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("failed to list partners: %w", err)
	}
	defer rows.Close()
	var partners []*Partner
	for rows.Next() {
		p := &Partner{}
		if err := rows.Scan(&p.Id, &p.Name, &p.ContactEmail, &p.Status, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("failed to scan partner row: %w", err)
		}
		partners = append(partners, p)
	}
	return partners, rows.Err()
}

func (m *AdminModel) SetPartnerStatus(id int64, status string) (*Partner, error) {
	if status != PartnerActive && status != PartnerSuspended {
		return nil, errors.New("invalid partner status")
	}
	if _, err := m.db.Exec(`UPDATE partners SET status = ? WHERE id = ?`, status, id); err != nil {
		return nil, fmt.Errorf("failed to update partner status: %w", err)
	}
	return m.GetPartner(id)
}

// ---- game ownership ----

// AssignOwnership assigns/updates game ownership (upsert, overwrites the old record; history goes to the audit log).
func (m *AdminModel) AssignOwnership(gameId string, partnerId, grantedBy int64) (*GameOwnership, error) {
	if strings.TrimSpace(gameId) == "" {
		return nil, errors.New("game id is required")
	}
	if _, err := m.db.Exec(
		`INSERT INTO game_ownership (game_id, partner_id, granted_by, granted_at, status)
		 VALUES (?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE partner_id = VALUES(partner_id),
			granted_by = VALUES(granted_by), granted_at = VALUES(granted_at), status = VALUES(status)`,
		gameId, partnerId, grantedBy, nowUTC(), OwnershipActive); err != nil {
		if _, err2 := m.db.Exec(
			`INSERT OR REPLACE INTO game_ownership (game_id, partner_id, granted_by, granted_at, status)
			 VALUES (?, ?, ?, ?, ?)`,
			gameId, partnerId, grantedBy, nowUTC(), OwnershipActive); err2 != nil {
			return nil, fmt.Errorf("failed to write game ownership: %w", err2)
		}
	}
	return m.GetOwnership(gameId)
}

func (m *AdminModel) GetOwnership(gameId string) (*GameOwnership, error) {
	o := &GameOwnership{}
	err := m.db.QueryRow(
		`SELECT game_id, partner_id, granted_by, granted_at, status FROM game_ownership WHERE game_id = ?`,
		gameId).Scan(&o.GameId, &o.PartnerId, &o.GrantedBy, &o.GrantedAt, &o.Status)
	if err == sql.ErrNoRows {
		return nil, ErrOwnershipMissing
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query game ownership: %w", err)
	}
	return o, nil
}

func (m *AdminModel) ListGamesByPartner(partnerId int64) ([]string, error) {
	rows, err := m.db.Query(
		`SELECT game_id FROM game_ownership WHERE partner_id = ? AND status = ? ORDER BY game_id`,
		partnerId, OwnershipActive)
	if err != nil {
		return nil, fmt.Errorf("failed to list partner games: %w", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("failed to scan partner game row: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ---- review submissions ----

// SubmitReview records a review submission (profile submissions have empty version_id; version
// submissions carry version_id). No pre-state validation here, the logic layer enforces it
// (duplicate submissions for the same game are rejected by the logic layer first).
func (m *AdminModel) SubmitReview(gameId, versionId string, submittedBy int64) (*GameReview, error) {
	res, err := m.db.Exec(
		`INSERT INTO game_reviews (game_id, version_id, submitted_by, submitted_at, status)
		 VALUES (?, ?, ?, ?, ?)`,
		gameId, versionId, submittedBy, nowUTC(), ReviewPending)
	if err != nil {
		return nil, fmt.Errorf("failed to submit review: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to read review id: %w", err)
	}
	return m.GetReview(id)
}

func (m *AdminModel) GetReview(id int64) (*GameReview, error) {
	r := &GameReview{}
	err := m.db.QueryRow(
		`SELECT id, game_id, version_id, submitted_by, submitted_at, status, reviewer_id, review_reason, reviewed_at
		 FROM game_reviews WHERE id = ?`, id).
		Scan(&r.Id, &r.GameId, &r.VersionId, &r.SubmittedBy, &r.SubmittedAt, &r.Status,
			&r.ReviewerId, &r.ReviewReason, &r.ReviewedAt)
	if err == sql.ErrNoRows {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query review: %w", err)
	}
	return r, nil
}

// DecideReview records a review decision: decision is approve/reject; reject must carry a reason (validated in the logic layer).
func (m *AdminModel) DecideReview(id, reviewerId int64, decision, reason string) (*GameReview, error) {
	if decision != ReviewApprove && decision != ReviewReject {
		return nil, errors.New("invalid review decision")
	}
	res, err := m.db.Exec(
		`UPDATE game_reviews SET status = ?, reviewer_id = ?, review_reason = ?, reviewed_at = ?
		 WHERE id = ? AND status = ?`,
		decision, reviewerId, reason, nowUTC(), id, ReviewPending)
	if err != nil {
		return nil, fmt.Errorf("failed to update review: %w", err)
	}
	if affected, err := res.RowsAffected(); err == nil && affected == 0 {
		// pending record not found: distinguish 404 from already decided
		if _, err2 := m.GetReview(id); err2 != nil {
			return nil, err2
		}
		return nil, errors.New("submission already decided")
	}
	return m.GetReview(id)
}

func (m *AdminModel) ListReviews(status string, limit, offset int) ([]*GameReview, int, error) {
	where, args := "", []any{}
	if status != "" {
		where = ` WHERE status = ?`
		args = append(args, status)
	}
	var total int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM game_reviews`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count reviews: %w", err)
	}
	query := `SELECT id, game_id, version_id, submitted_by, submitted_at, status, reviewer_id, review_reason, reviewed_at
		FROM game_reviews` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := m.db.Query(query, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list reviews: %w", err)
	}
	defer rows.Close()
	reviews := []*GameReview{}
	for rows.Next() {
		r := &GameReview{}
		if err := rows.Scan(&r.Id, &r.GameId, &r.VersionId, &r.SubmittedBy, &r.SubmittedAt, &r.Status,
			&r.ReviewerId, &r.ReviewReason, &r.ReviewedAt); err != nil {
			return nil, 0, fmt.Errorf("failed to scan review row: %w", err)
		}
		reviews = append(reviews, r)
	}
	return reviews, total, rows.Err()
}

// ---- versions ----

const versionSelectColumns = `id, game_id, version, changelog, package_name, version_code, sign_fingerprint, size_bytes, hash, storage_url, status, review_reason, created_at`

// CreateVersion creates a new version (draft); channel package fields are recorded along with GP-104.
func (m *AdminModel) CreateVersion(v *GameVersion) (*GameVersion, error) {
	if v == nil || strings.TrimSpace(v.GameId) == "" || strings.TrimSpace(v.Version) == "" {
		return nil, errors.New("game id and version are required")
	}
	v.Id = fmt.Sprintf("ver-%s", uuid.NewString())
	v.Version = strings.TrimSpace(v.Version)
	v.Status = VersionStatusDraft
	v.CreatedAt = nowUTC()
	if _, err := m.db.Exec(
		`INSERT INTO game_versions (id, game_id, version, changelog, package_name, version_code,
			sign_fingerprint, size_bytes, hash, storage_url, status, review_reason, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)`,
		v.Id, v.GameId, v.Version, v.Changelog, v.PackageName, v.VersionCode,
		v.SignFingerprint, v.SizeBytes, v.Hash, v.StorageUrl, v.Status, v.CreatedAt); err != nil {
		return nil, fmt.Errorf("failed to create version: %w", err)
	}
	return v, nil
}

func (m *AdminModel) GetVersion(id string) (*GameVersion, error) {
	v := &GameVersion{}
	err := m.db.QueryRow(
		`SELECT `+versionSelectColumns+` FROM game_versions WHERE id = ?`, id).
		Scan(&v.Id, &v.GameId, &v.Version, &v.Changelog, &v.PackageName, &v.VersionCode,
			&v.SignFingerprint, &v.SizeBytes, &v.Hash, &v.StorageUrl, &v.Status, &v.ReviewReason, &v.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrVersionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query version: %w", err)
	}
	return v, nil
}

func (m *AdminModel) ListVersionsByGame(gameId string) ([]*GameVersion, error) {
	rows, err := m.db.Query(
		`SELECT `+versionSelectColumns+` FROM game_versions WHERE game_id = ? ORDER BY id`, gameId)
	if err != nil {
		return nil, fmt.Errorf("failed to list versions: %w", err)
	}
	defer rows.Close()
	versions := []*GameVersion{}
	for rows.Next() {
		v := &GameVersion{}
		if err := rows.Scan(&v.Id, &v.GameId, &v.Version, &v.Changelog, &v.PackageName, &v.VersionCode,
			&v.SignFingerprint, &v.SizeBytes, &v.Hash, &v.StorageUrl, &v.Status, &v.ReviewReason, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("failed to scan version row: %w", err)
		}
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

func (m *AdminModel) SetVersionStatus(id, status, reason string) (*GameVersion, error) {
	switch status {
	case VersionStatusDraft, VersionStatusPending, VersionStatusApproved, VersionStatusRejected, VersionStatusPublished, VersionStatusRevoked:
	default:
		return nil, errors.New("invalid version status")
	}
	if _, err := m.db.Exec(
		`UPDATE game_versions SET status = ?, review_reason = ? WHERE id = ?`, status, reason, id); err != nil {
		return nil, fmt.Errorf("failed to update version status: %w", err)
	}
	return m.GetVersion(id)
}

// PublishVersion publishes a channel package: only approved versions can be published; rejected
// when version_code is lower than the currently published version (prevents a lower-version
// package overwriting a published update, F07). Comparison is skipped when version_code is 0.
func (m *AdminModel) PublishVersion(id string) (*GameVersion, error) {
	v, err := m.GetVersion(id)
	if err != nil {
		return nil, err
	}
	if v.Status != VersionStatusApproved {
		return nil, errors.New("only approved versions can be published")
	}
	if v.VersionCode > 0 {
		var latestCode int64
		err := m.db.QueryRow(
			`SELECT COALESCE(MAX(version_code), 0) FROM game_versions WHERE game_id = ? AND status = ?`,
			v.GameId, VersionStatusPublished).Scan(&latestCode)
		if err == nil && latestCode > v.VersionCode {
			return nil, errors.New("cannot publish a package version lower than the currently published version")
		}
		if err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("failed to query published version: %w", err)
		}
	}
	return m.SetVersionStatus(id, VersionStatusPublished, "")
}

// RevokeVersion revokes a channel package: only published versions can be revoked.
func (m *AdminModel) RevokeVersion(id string) (*GameVersion, error) {
	v, err := m.GetVersion(id)
	if err != nil {
		return nil, err
	}
	if v.Status != VersionStatusPublished {
		return nil, errors.New("only published versions can be revoked")
	}
	return m.SetVersionStatus(id, VersionStatusRevoked, "")
}

// UpdateVersionPackage backfills the package fingerprint (GP-105): after a partner uploads a
// platform-hosted package, update hash/size/storage URL. Package swap is allowed only for
// draft/pending/rejected; forbidden for approved/published/revoked (no package swap after review
// and publish, same principle as the GP-104 anti-rollback guard).
func (m *AdminModel) UpdateVersionPackage(id, hash string, sizeBytes int64, storageUrl string) (*GameVersion, error) {
	v, err := m.GetVersion(id)
	if err != nil {
		return nil, err
	}
	switch v.Status {
	case VersionStatusDraft, VersionStatusPending, VersionStatusRejected:
	default:
		return nil, ErrVersionPackageLocked
	}
	if _, err := m.db.Exec(
		`UPDATE game_versions SET hash = ?, size_bytes = ?, storage_url = ? WHERE id = ?`,
		hash, sizeBytes, storageUrl, id); err != nil {
		return nil, fmt.Errorf("failed to update version package: %w", err)
	}
	return m.GetVersion(id)
}

// GetLatestPublishedVersion fetches the game's currently published version (GP-105 controlled
// download resolution): ordered by version_code desc with created_at as tiebreaker; returns
// ErrVersionNotFound when no published version exists.
func (m *AdminModel) GetLatestPublishedVersion(gameId string) (*GameVersion, error) {
	v := &GameVersion{}
	err := m.db.QueryRow(
		`SELECT `+versionSelectColumns+` FROM game_versions
		 WHERE game_id = ? AND status = ?
		 ORDER BY version_code DESC, created_at DESC LIMIT 1`,
		gameId, VersionStatusPublished).
		Scan(&v.Id, &v.GameId, &v.Version, &v.Changelog, &v.PackageName, &v.VersionCode,
			&v.SignFingerprint, &v.SizeBytes, &v.Hash, &v.StorageUrl, &v.Status, &v.ReviewReason, &v.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrVersionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query published version: %w", err)
	}
	return v, nil
}

// ---- audit ----

// WriteAudit appends an audit record; whether an audit write failure is only logged is the caller's decision (this layer returns the error).
func (m *AdminModel) WriteAudit(entry *AuditLog) error {
	if entry == nil {
		return errors.New("audit entry required")
	}
	if _, err := m.db.Exec(
		`INSERT INTO audit_logs (actor_id, actor_role, action, resource_type, resource_id, before_json, after_json, ip, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ActorId, entry.ActorRole, entry.Action, entry.ResourceType, entry.ResourceId,
		entry.BeforeJson, entry.AfterJson, entry.Ip, nowUTC()); err != nil {
		return fmt.Errorf("failed to write audit log: %w", err)
	}
	return nil
}

func (m *AdminModel) ListAuditLogs(resourceType string, limit, offset int) ([]*AuditLog, int, error) {
	where, args := "", []any{}
	if resourceType != "" {
		where = ` WHERE resource_type = ?`
		args = append(args, resourceType)
	}
	var total int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM audit_logs`+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count audit logs: %w", err)
	}
	rows, err := m.db.Query(
		`SELECT id, actor_id, actor_role, action, resource_type, resource_id, before_json, after_json, ip, created_at
		 FROM audit_logs`+where+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list audit logs: %w", err)
	}
	defer rows.Close()
	logs := []*AuditLog{}
	for rows.Next() {
		l := &AuditLog{}
		if err := rows.Scan(&l.Id, &l.ActorId, &l.ActorRole, &l.Action, &l.ResourceType, &l.ResourceId,
			&l.BeforeJson, &l.AfterJson, &l.Ip, &l.CreatedAt); err != nil {
			return nil, 0, fmt.Errorf("failed to scan audit log row: %w", err)
		}
		logs = append(logs, l)
	}
	return logs, total, rows.Err()
}
