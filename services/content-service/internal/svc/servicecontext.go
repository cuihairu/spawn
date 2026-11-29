package svc

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tappi/tappi/services/content-service/client"
	"github.com/tappi/tappi/services/content-service/internal/config"
	"github.com/tappi/tappi/services/content-service/model"
	"github.com/tappi/tappi/services/content-service/utils"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/mattn/go-sqlite3"
)

type ServiceContext struct {
	Config             config.Config
	GuideRepository    model.GuideStore
	CommentRepository  model.CommentStore
	FavoriteRepository model.FavoriteStore
	Auth               *utils.Auth
	GameCatalogClient  *client.GameCatalogClient
}

func NewServiceContext(c config.Config) *ServiceContext {
	// DSN containing file: or .db means SQLite (dev/test), otherwise MySQL
	// (same detection as user-service.NewServiceContext / game-catalog).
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

	// Startup connectivity check, fail fast
	if err := db.Ping(); err != nil {
		panic(fmt.Sprintf("database connection test failed: %v", err))
	}

	guideModel := model.NewGuideModel(db)
	commentModel := model.NewCommentModel(db)
	favoriteModel := model.NewFavoriteModel(db)

	// Create tables + seed empty tables with embedded data (initializes demo
	// content on first startup)
	if err := guideModel.CreateGuidesTable(); err != nil {
		panic(fmt.Sprintf("failed to create guides table: %v", err))
	}
	if err := guideModel.SeedIfEmpty(); err != nil {
		panic(fmt.Sprintf("failed to seed guide data: %v", err))
	}
	if err := commentModel.CreateCommentsTable(); err != nil {
		panic(fmt.Sprintf("failed to create comments table: %v", err))
	}
	if err := commentModel.SeedIfEmpty(); err != nil {
		panic(fmt.Sprintf("failed to seed comment data: %v", err))
	}
	if err := favoriteModel.CreateFavoritesTable(); err != nil {
		panic(fmt.Sprintf("failed to create favorites table: %v", err))
	}

	// Initialize the auth helper
	auth := utils.NewAuth(c.Auth.JWTSecret)

	// Initialize the game catalog service client
	gameCatalogClient := client.NewGameCatalogClient(
		c.Services.GameCatalog.BaseURL,
		time.Duration(c.Services.GameCatalog.Timeout)*time.Millisecond,
	)

	return &ServiceContext{
		Config:             c,
		GuideRepository:    guideModel,
		CommentRepository:  commentModel,
		FavoriteRepository: favoriteModel,
		Auth:               auth,
		GameCatalogClient:  gameCatalogClient,
	}
}

// ensureSQLiteDir pre-creates the parent directory for SQLite file DSNs; in-memory
// and path-less DSNs are returned unchanged.
// Directory creation failures are not reported here; the later Ping surfaces the
// real cause.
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
