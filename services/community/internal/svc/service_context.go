// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package svc

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tappi/tappi/services/community/internal/config"
	"github.com/tappi/tappi/services/community/internal/middleware"
	"github.com/tappi/tappi/services/community/internal/model"
	"github.com/tappi/tappi/services/community/internal/moderation"
	"github.com/tappi/tappi/services/community/internal/realtime"
	"github.com/tappi/tappi/services/community/utils"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
)

type ServiceContext struct {
	Config config.Config
	Auth   rest.Middleware
	Jwt    *utils.Auth

	PostRepo         model.PostStore
	TopicRepo        model.TopicStore
	FollowRepo       model.FollowStore
	CommentRepo      model.CommentStore
	NotificationRepo model.NotificationStore
	MessageRepo      model.DirectMessageStore
	ReportRepo       model.ReportStore
	DesignRepo       model.DesignStore

	// BlockedWords is the normalized sensitive-word list (empty config falls back to the built-in default);
	// AdminSet is the set of moderation-admin ids (precomputed from config, used to view and handle the report queue).
	BlockedWords []string
	AdminSet     map[int64]bool

	// Realtime is the realtime event publisher (realtime-hub); no-op when Url is not configured.
	Realtime realtime.Publisher
}

// IsAdmin reports whether the user is a moderation admin.
func (svcCtx *ServiceContext) IsAdmin(userId int64) bool {
	return svcCtx.AdminSet[userId]
}

func NewServiceContext(c config.Config) *ServiceContext {
	// Startup guard for the JWT secret: an empty secret refuses to start;
	// the built-in demo secret warns loudly (visible in the source, and tokens
	// signed with it can forge any user).
	if err := utils.ValidateJWTSecret(c.Auth.JWTSecret); err != nil {
		panic(err.Error())
	}
	if c.Auth.JWTSecret == utils.WellKnownDevJWTSecret {
		logx.Errorf("using the built-in demo JWT secret: it must be overridden with the JWT_SECRET env var outside local development, otherwise anyone can forge login tokens")
	}

	// Startup validation of the moderation-admin config (the demo default [1] refuses to start on MySQL production deployments).
	if err := validateModerationAdmins(c.MySQL.DataSource, c.Moderation.AdminUserIds); err != nil {
		panic(err.Error())
	}

	jwtTool := utils.NewAuth(c.Auth.JWTSecret)

	// A DSN containing file: or .db means SQLite (dev/test), otherwise MySQL (same detection as
	// user-service.NewServiceContext / game-catalog / content-service).
	var db *sql.DB
	var err error

	dataSource := c.MySQL.DataSource
	if strings.Contains(dataSource, "file:") || strings.Contains(dataSource, ".db") {
		dataSource = ensureSQLiteDir(dataSource)
		db, err = sql.Open("sqlite3", dataSource)
	} else {
		db, err = sql.Open("mysql", dataSource)
	}
	if err != nil {
		panic(fmt.Sprintf("failed to connect to database: %v", err))
	}

	// Startup connectivity check; fail fast on error
	if err := db.Ping(); err != nil {
		panic(fmt.Sprintf("database connection test failed: %v", err))
	}

	topicModel := model.NewTopicModel(db)
	postModel := model.NewPostModel(db)
	followModel := model.NewFollowModel(db)

	// Create tables + seed the embedded data when tables are empty (first-startup demo content)
	if err := topicModel.CreateTopicsTable(); err != nil {
		panic(fmt.Sprintf("failed to create topic table: %v", err))
	}
	if err := topicModel.SeedIfEmpty(); err != nil {
		panic(fmt.Sprintf("failed to seed topic data: %v", err))
	}
	if err := postModel.CreatePostsTable(); err != nil {
		panic(fmt.Sprintf("failed to create post table: %v", err))
	}
	if err := postModel.SeedIfEmpty(); err != nil {
		panic(fmt.Sprintf("failed to seed post data: %v", err))
	}
	if err := followModel.CreateFollowsTable(); err != nil {
		panic(fmt.Sprintf("failed to create follow table: %v", err))
	}
	if err := postModel.CreatePostLikesTable(); err != nil {
		panic(fmt.Sprintf("failed to create post like table: %v", err))
	}
	commentModel := model.NewCommentModel(db)
	if err := commentModel.CreateCommentsTable(); err != nil {
		panic(fmt.Sprintf("failed to create comment table: %v", err))
	}
	notificationModel := model.NewNotificationModel(db)
	if err := notificationModel.CreateNotificationsTable(); err != nil {
		panic(fmt.Sprintf("failed to create notification table: %v", err))
	}
	reportModel := model.NewReportModel(db)
	if err := reportModel.CreateReportsTable(); err != nil {
		panic(fmt.Sprintf("failed to create report table: %v", err))
	}
	messageModel := model.NewDirectMessageModel(db)
	if err := messageModel.CreateDirectMessagesTable(); err != nil {
		panic(fmt.Sprintf("failed to create direct message table: %v", err))
	}
	designModel := model.NewDesignModel(db)
	if err := designModel.CreateBreakdownsTable(); err != nil {
		panic(fmt.Sprintf("failed to create design breakdown table: %v", err))
	}
	// First design-breakdown seed (written when the table is empty; failure does not block community startup)
	if err := designModel.SeedIfEmpty(); err != nil {
		logx.Errorf("failed to write design seed data (skipping): %v", err)
	}

	// Moderation config: an empty sensitive-word config falls back to the built-in default list;
	// the admin set is precomputed into a map for O(1) lookups.
	blockedWords := moderation.NormalizeWords(c.Moderation.BlockedWords)
	if len(blockedWords) == 0 {
		blockedWords = moderation.NormalizeWords(moderation.DefaultBlockedWords)
	}
	adminSet := make(map[int64]bool, len(c.Moderation.AdminUserIds))
	for _, id := range c.Moderation.AdminUserIds {
		adminSet[id] = true
	}

	return &ServiceContext{
		Config:           c,
		Auth:             middleware.NewAuthMiddleware(jwtTool).Handle,
		Jwt:              jwtTool,
		PostRepo:         postModel,
		TopicRepo:        topicModel,
		FollowRepo:       followModel,
		CommentRepo:      commentModel,
		NotificationRepo: notificationModel,
		MessageRepo:      messageModel,
		DesignRepo:       designModel,
		ReportRepo:       reportModel,
		BlockedWords:     blockedWords,
		AdminSet:         adminSet,
		Realtime:         realtime.NewPublisher(c.Realtime.Url, c.Realtime.InternalToken),
	}
}

// ensureSQLiteDir precreates the parent directory for an SQLite file DSN;
// in-memory databases and path-less DSNs are returned as-is.
// Directory creation failures are not reported here; the later Ping exposes the real cause.
func ensureSQLiteDir(dsn string) string {
	path := strings.TrimPrefix(dsn, "file:")
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	if path == "" || path == ":memory:" {
		return dsn
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	return dsn
}

// validateModerationAdmins validates the moderation-admin config at startup:
//   - MySQL (production posture): the demo default [1] makes the first
//     registrant a moderation admin, so startup is refused; an empty list
//     is treated as an explicit opt-out of moderation handling, warning only;
//   - SQLite (dev/test): lenient, warning when the demo default is hit.
func validateModerationAdmins(dataSource string, adminIds []int64) error {
	isDemoDefault := len(adminIds) == 1 && adminIds[0] == 1
	isSQLite := strings.Contains(dataSource, "file:") || strings.Contains(dataSource, ".db")

	if isSQLite {
		if isDemoDefault {
			logx.Errorf("Moderation.AdminUserIds is the demo default [1] (first registrant becomes a moderation admin): local development only")
		}
		return nil
	}
	if isDemoDefault {
		return fmt.Errorf("Moderation.AdminUserIds is the demo default [1] (first registrant becomes a moderation admin); a MySQL deployment must explicitly configure a real admin list")
	}
	if len(adminIds) == 0 {
		logx.Errorf("Moderation.AdminUserIds is empty: nobody can view or handle the report queue (moderation handling disabled)")
	}
	return nil
}
