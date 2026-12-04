package logic

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tappi/tappi/services/game-catalog/internal/analytics"
	"github.com/tappi/tappi/services/game-catalog/internal/store"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// DownloadResult validated artifacts of a controlled download: the version record plus an opened read-only package handle.
// The file handle is closed by the handler layer (defer File.Close).
type DownloadResult struct {
	Version *model.GameVersion
	File    *os.File
	Size    int64
	Ext     string
	ModTime time.Time
}

type DownloadVersionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDownloadVersionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DownloadVersionLogic {
	return &DownloadVersionLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Download GP-105 controlled download read side: only admits versions that are
// "game-matching + published + platform-hosted"; missing/unpublished/cross-game all return 404 without
// leaking version existence. If the package is not hosted on the platform (the partner only registered
// an external storage_url) it returns 409 so the client falls back to the store link (F08).
func (l *DownloadVersionLogic) Download(gameId, versionId, channel string) (*DownloadResult, error) {
	if l.svcCtx.PackageStore == nil {
		return nil, newAPIError(http.StatusInternalServerError, "package storage not configured")
	}
	// GP-002 capability gate: game-catalog not wired to courier-adapter (CourierDownload nil)
	// = no gating (no-op; an unwired deployment does not break existing downloads); once wired, a game
	// without platform package-download capability → 403 download refused (fail-closed; a missing
	// mapping or query failure is also refused, same policy as the login/payment/support capability gates).
	if l.svcCtx.CourierDownload != nil {
		enabled, err := l.svcCtx.CourierDownload.DownloadEnabled(gameId)
		if err != nil {
			l.Errorf("resolve download capability for game %s failed: %v", gameId, err)
			return nil, newAPIError(http.StatusBadGateway, "failed to resolve download capability")
		}
		if !enabled {
			return nil, newAPIError(http.StatusForbidden, "package download is not enabled for this game")
		}
	}
	v, err := l.svcCtx.AdminRepository.GetVersion(versionId)
	if errors.Is(err, model.ErrVersionNotFound) {
		return nil, newAPIError(http.StatusNotFound, "version not found or not published")
	}
	if err != nil {
		l.Errorf("get version failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query versions")
	}
	if v.GameId != gameId || v.Status != model.VersionStatusPublished {
		return nil, newAPIError(http.StatusNotFound, "version not found or not published")
	}
	if !strings.HasPrefix(v.StorageUrl, store.PackageURLScheme) {
		return nil, newAPIError(http.StatusConflict, "package is not hosted on the platform, use the storage URL or store link instead")
	}
	f, size, err := l.svcCtx.PackageStore.Open(v.Id)
	if errors.Is(err, store.ErrPackageNotFound) {
		l.Errorf("package file missing for %s (storage_url=%s)", v.Id, v.StorageUrl)
		return nil, newAPIError(http.StatusInternalServerError, "package file missing")
	}
	if err != nil {
		l.Errorf("open package failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to read package")
	}
	// Parse extension/timestamp before the handler closes the handle, to avoid use-after-close
	ext := strings.TrimPrefix(strings.TrimPrefix(v.StorageUrl, store.PackageURLScheme), v.Id)
	if !strings.HasPrefix(ext, ".") {
		ext = ".bin"
	}
	var modTime time.Time
	if t, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil {
		modTime = t
	}
	l.emitDownload(gameId, channel)
	return &DownloadResult{
		Version: v,
		File:    f,
		Size:    size,
		Ext:     ext,
		ModTime: modTime,
	}, nil
}

// emitDownload GP-402/F24: package download fact event (funnel stage). Records one entry per successful
// download start (downloads are repeatable, so event_id uses a random fact ID instead of a derived key);
// fire-and-forget, does not block the streaming response. GP-403: with a channel, the event carries the
// channel identifier (channels watch funnel/channel-package effectiveness) and an extra channel-package download count is recorded.
func (l *DownloadVersionLogic) emitDownload(gameId, channel string) {
	channel = strings.TrimSpace(channel)
	if channel != "" {
		// Channel package tracking: an invalid channel does not block the download (RecordDownloadClick swallows errors internally)
		NewPromoLogic(l.ctx, l.svcCtx).RecordDownloadClick(&types.PromoDownloadClickRequest{
			Channel: channel, GameId: gameId,
		})
	}
	if l.svcCtx.AnalyticsSvc == nil || !l.svcCtx.AnalyticsSvc.Enabled() {
		return
	}
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return
	}
	l.svcCtx.AnalyticsSvc.Emit(analytics.Event{
		EventId:   "download:" + hex.EncodeToString(buf),
		EventType: analytics.EventDownload,
		UserId:    l.userID(),
		GameId:    gameId,
		Channel:   channel,
	})
}

func (l *DownloadVersionLogic) userID() int64 {
	if id, ok := l.ctx.Value("user_id").(int64); ok {
		return id
	}
	return 0
}
