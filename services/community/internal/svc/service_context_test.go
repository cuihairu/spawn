package svc

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tappi/tappi/services/community/internal/config"
	"github.com/tappi/tappi/services/community/internal/model"

	_ "github.com/mattn/go-sqlite3"
)

// baseConfig 指向临时目录的文件 SQLite DSN（ensureSQLiteDir 会预创目录）。
func baseConfig(t *testing.T) config.Config {
	t.Helper()
	var c config.Config
	c.MySQL.DataSource = "file:" + filepath.Join(t.TempDir(), "community.db")
	c.Auth.JWTSecret = "svc-test-secret"
	return c
}

// TestNewServiceContext_SQLiteSeed 成功装配：建表 + 种子写入 + 三个仓库就绪。
func TestNewServiceContext_SQLiteSeed(t *testing.T) {
	ctx := NewServiceContext(baseConfig(t))

	if ctx.Auth == nil || ctx.Jwt == nil ||
		ctx.PostRepo == nil || ctx.TopicRepo == nil || ctx.FollowRepo == nil {
		t.Fatalf("incomplete context: %+v", ctx)
	}
	if ctx.Config.Auth.JWTSecret != "svc-test-secret" {
		t.Fatalf("config not retained: %+v", ctx.Config.Auth)
	}

	topic, err := ctx.TopicRepo.Get(1)
	if err != nil || topic.Name != "《黑神话：悟空》" {
		t.Fatalf("seeded topic = %+v, %v", topic, err)
	}
	post, err := ctx.PostRepo.Get(1)
	if err != nil || post.Title == "" {
		t.Fatalf("seeded post = %+v, %v", post, err)
	}
	if _, total := ctx.PostRepo.List(model.PostListFilter{Limit: 50}); total != 2 {
		t.Fatalf("seeded post total = %d, want 2", total)
	}
}

// TestNewServiceContext_SQLiteDirAndQueryParams DSN 带查询参数且父目录不存在：
// ensureSQLiteDir 截断 ?、预创目录后正常装配。
func TestNewServiceContext_SQLiteDirAndQueryParams(t *testing.T) {
	c := baseConfig(t)
	c.MySQL.DataSource += "?_busy_timeout=5000"

	ctx := NewServiceContext(c)
	if _, err := ctx.TopicRepo.Get(1); err != nil {
		t.Fatalf("seeded topic via param DSN: %v", err)
	}
}

// TestNewServiceContext_InMemoryDSN 内存库原样透传（ensureSQLiteDir 的
// ":memory:" 跳过分支），连接池钳制 1 保证表在同连接上存活，种子可读。
func TestNewServiceContext_InMemoryDSN(t *testing.T) {
	c := baseConfig(t)
	c.MySQL.DataSource = "file::memory:"

	ctx := NewServiceContext(c)
	topic, err := ctx.TopicRepo.Get(1)
	if err != nil || !topic.IsOfficial {
		t.Fatalf("in-memory seeded topic = %+v, %v", topic, err)
	}
}

// TestNewServiceContext_MemoryQueryParamsDSN "file:?..." 形式：截参数后路径为空，
// 走 ensureSQLiteDir 的空路径跳过分支，mode=memory 建共享内存库。
func TestNewServiceContext_MemoryQueryParamsDSN(t *testing.T) {
	c := baseConfig(t)
	c.MySQL.DataSource = "file:?mode=memory&cache=shared"

	ctx := NewServiceContext(c)
	if _, err := ctx.TopicRepo.Get(1); err != nil {
		t.Fatalf("shared-memory seeded topic: %v", err)
	}
}

// TestNewServiceContext_UnparsableDSN 非法 DSN → MySQL 驱动在 Open 期即报错。
func TestNewServiceContext_UnparsableDSN(t *testing.T) {
	c := baseConfig(t)
	c.MySQL.DataSource = "not-a-dsn"

	defer func() {
		v := recover()
		if v == nil || !strings.Contains(fmt.Sprint(v), "failed to connect to database") {
			t.Fatalf("panic = %v, want failed to connect to database", v)
		}
	}()
	NewServiceContext(c)
}

// TestNewServiceContext_MySQLDialFail 可解析但不可达的 MySQL DSN → Ping 期
// 连接测试失败 panic。
func TestNewServiceContext_MySQLDialFail(t *testing.T) {
	c := baseConfig(t)
	c.MySQL.DataSource = "user:pw@tcp(127.0.0.1:1)/community"

	defer func() {
		v := recover()
		if v == nil || !strings.Contains(fmt.Sprint(v), "database connection test failed") {
			t.Fatalf("panic = %v, want database connection test failed", v)
		}
	}()
	NewServiceContext(c)
}

// precreateDB 按粒度预建只读测试库：Ping 先行（建文件），再按需建表/种子。
func precreateDB(t *testing.T, path string, withTopics, topicsSeeded, withPosts, postsSeeded, withFollows bool) {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatalf("precreate open: %v", err)
	}
	defer db.Close()
	if err := db.Ping(); err != nil {
		t.Fatalf("precreate ping: %v", err)
	}

	tm := model.NewTopicModel(db)
	pm := model.NewPostModel(db)
	if withTopics {
		if err := tm.CreateTopicsTable(); err != nil {
			t.Fatalf("precreate topics table: %v", err)
		}
	}
	if topicsSeeded {
		if err := tm.SeedIfEmpty(); err != nil {
			t.Fatalf("precreate topics seed: %v", err)
		}
	}
	if withPosts {
		if err := pm.CreatePostsTable(); err != nil {
			t.Fatalf("precreate posts table: %v", err)
		}
	}
	if postsSeeded {
		if err := pm.SeedIfEmpty(); err != nil {
			t.Fatalf("precreate posts seed: %v", err)
		}
	}
	if withFollows {
		fm := model.NewFollowModel(db)
		if err := fm.CreateFollowsTable(); err != nil {
			t.Fatalf("precreate follows table: %v", err)
		}
	}
}

// roNewServiceContext 以只读 DSN 打开预建库（写路径全部失败）。
func roNewServiceContext(t *testing.T, path string) {
	t.Helper()
	c := baseConfig(t)
	c.MySQL.DataSource = "file:" + path + "?mode=ro"
	NewServiceContext(c)
}

// wantPanic 断言 recover 值为包含 want 的字符串。
func wantPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		v := recover()
		if v == nil || !strings.Contains(fmt.Sprint(v), want) {
			t.Fatalf("panic = %v, want containing %q", v, want)
		}
	}()
	fn()
}

// 以下五例沿启动序列逐段推进，覆盖五处建表/种子 panic 分支。

func TestNewServiceContext_RO_NoTablesPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, false, false, false, false, false)

	wantPanic(t, "failed to create topic table", func() { roNewServiceContext(t, path) })
}

func TestNewServiceContext_RO_TopicSeedPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, false, false, false, false)

	wantPanic(t, "failed to seed topic data", func() { roNewServiceContext(t, path) })
}

func TestNewServiceContext_RO_PostsTablePanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, false, false, false)

	wantPanic(t, "failed to create post table", func() { roNewServiceContext(t, path) })
}

func TestNewServiceContext_RO_PostSeedPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, true, false, false)

	wantPanic(t, "failed to seed post data", func() { roNewServiceContext(t, path) })
}

func TestNewServiceContext_RO_FollowsTablePanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, true, true, false)

	wantPanic(t, "failed to create follow table", func() { roNewServiceContext(t, path) })
}

// Sixth tier: full db ready except the post_likes table missing → CREATE fails on the read-only db,
// the SQLite→MySQL dual-format fallback also fails → panic (failed to create post like table).
func TestNewServiceContext_RO_PostLikesTablePanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, true, true, true)

	wantPanic(t, "failed to create post like table", func() { roNewServiceContext(t, path) })
}

// --- 第七至九级：启动序列尾部四表（点赞/评论/通知/举报，通知表为通知系统新增段） ---
// 尾表无种子步骤，纯建表 panic；单独 helper 控制，避免 precreateDB 位置布尔无限加长。

// precreateTailTables 在已就绪的预建库上按需补建尾部四表（按启动顺序）。
func precreateTailTables(t *testing.T, path string, withPostLikes, withComments, withNotifications, withReports bool) {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatalf("precreate tail open: %v", err)
	}
	defer db.Close()
	if withPostLikes {
		pm := model.NewPostModel(db)
		if err := pm.CreatePostLikesTable(); err != nil {
			t.Fatalf("precreate post_likes table: %v", err)
		}
	}
	if withComments {
		cm := model.NewCommentModel(db)
		if err := cm.CreateCommentsTable(); err != nil {
			t.Fatalf("precreate comments table: %v", err)
		}
	}
	if withNotifications {
		nm := model.NewNotificationModel(db)
		if err := nm.CreateNotificationsTable(); err != nil {
			t.Fatalf("precreate notifications table: %v", err)
		}
	}
	if withReports {
		rm := model.NewReportModel(db)
		if err := rm.CreateReportsTable(); err != nil {
			t.Fatalf("precreate reports table: %v", err)
		}
	}
}

func TestNewServiceContext_RO_CommentsTablePanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, true, true, true)
	precreateTailTables(t, path, true, false, false, false)

	wantPanic(t, "create comment table failed", func() { roNewServiceContext(t, path) })
}

func TestNewServiceContext_RO_NotificationsTablePanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, true, true, true)
	precreateTailTables(t, path, true, true, false, false)

	wantPanic(t, "failed to create notification table", func() { roNewServiceContext(t, path) })
}

func TestNewServiceContext_RO_ReportsTablePanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "community.db")
	precreateDB(t, path, true, true, true, true, true)
	precreateTailTables(t, path, true, true, true, false)

	wantPanic(t, "failed to create report table", func() { roNewServiceContext(t, path) })
}

// TestNewServiceContext_ModerationAdminSet 审核管理员名单预计算成
// AdminSet map（O(1) 判断），名单内命中、名单外不误判。
func TestNewServiceContext_ModerationAdminSet(t *testing.T) {
	c := baseConfig(t)
	c.Moderation.AdminUserIds = []int64{7, 9}

	ctx := NewServiceContext(c)
	if !ctx.AdminSet[7] || !ctx.AdminSet[9] {
		t.Fatalf("admin ids missing from AdminSet: %+v", ctx.AdminSet)
	}
	if ctx.AdminSet[8] {
		t.Fatal("non-admin id must not be in AdminSet")
	}
	if len(ctx.AdminSet) != 2 {
		t.Fatalf("AdminSet size = %d, want 2", len(ctx.AdminSet))
	}
}

// TestValidateModerationAdmins moderation-admin config guard: MySQL refuses the demo default [1]
// (first registrant becomes admin); SQLite allows it, relying only on the startup log warning.
func TestValidateModerationAdmins(t *testing.T) {
	cases := []struct {
		name    string
		dsn     string
		admins  []int64
		wantErr bool
	}{
		{"mysql demo default refused", "user:pw@tcp(localhost:3306)/community", []int64{1}, true},
		{"mysql empty list allowed", "user:pw@tcp(localhost:3306)/community", nil, false},
		{"mysql real list allowed", "user:pw@tcp(localhost:3306)/community", []int64{7, 9}, false},
		{"sqlite demo default allowed", "file:data/community.db", []int64{1}, false},
		{"sqlite empty allowed", ":memory:", nil, false},
		{"sqlite real list allowed", "file:data/community.db", []int64{7}, false},
	}
	for _, tc := range cases {
		err := validateModerationAdmins(tc.dsn, tc.admins)
		if tc.wantErr && err == nil {
			t.Fatalf("%s: expected refusal, got nil", tc.name)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("%s: expected pass, got %v", tc.name, err)
		}
	}
}

// TestNewServiceContext_MySQLDemoAdminsPanic MySQL posture + demo default [1] →
// startup panic (production forces an explicitly configured admin list).
func TestNewServiceContext_MySQLDemoAdminsPanic(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("demo admin list on MySQL must panic at startup")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "demo default") {
			t.Fatalf("panic = %v, want demo-default admin message", r)
		}
	}()

	var c config.Config
	c.MySQL.DataSource = "user:pw@tcp(localhost:3306)/community"
	c.Auth.JWTSecret = "svc-test-secret"
	c.Moderation.AdminUserIds = []int64{1}
	NewServiceContext(c)
}

// TestNewServiceContext_EmptyJWTSecretPanics 空 JWT 密钥 → 启动拒绝。
func TestNewServiceContext_EmptyJWTSecretPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("empty jwt secret must panic at startup")
		}
	}()

	c := baseConfig(t)
	c.Auth.JWTSecret = "  "
	NewServiceContext(c)
}
