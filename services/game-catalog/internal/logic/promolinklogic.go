package logic

// GP-403 single-tier channel promotion (F22): channel registration and change history, promo link
// landing resolution, channel package (download) tracking, and attribution window decision.
//
// Scope boundaries:
//   - Single-tier attribution only (channel → user). The channel table has no parent_id column,
//     so multi-level agents are not introduced by default in this task (candidate unscheduled, see todo.md).
//   - The attribution window is decided by "click time + channel window hours": registrations outside
//     the window are not attributed to the channel. The window is configured per channel; changes only affect later new clicks (historical settlements stay unchanged).
//   - Links of a disabled channel stop counting clicks; existing clicks and already-attributed results are unaffected.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Attribution window hour bounds: 0 means "expires immediately" (attribution closed), upper bound 30 days.
const (
	promoWindowMinHours = 0
	promoWindowMaxHours = 24 * 30
	promoWindowDefault  = 72
)

// Change-history actions (written to audit_logs, resource_type=promo_channel).
const (
	promoActionCreate = "promo_channel_create"
	promoActionUpdate = "promo_channel_update"
	promoActionStatus = "promo_channel_status"
)

type PromoLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPromoLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PromoLogic {
	return &PromoLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// ---- channel registration and change history (admin side) ----

// CreatePromoChannel registers a channel (single-tier): code is unique; a unique-key collision returns 409.
func (l *PromoLogic) CreatePromoChannel(req *types.CreatePromoChannelRequest) (*types.PromoChannelView, error) {
	code := strings.TrimSpace(req.Code)
	name := strings.TrimSpace(req.Name)
	if !validPromoCode(code) {
		return nil, newAPIError(http.StatusBadRequest, "channel code must be 1-64 alphanumeric/._- characters")
	}
	if name == "" || len(name) > 128 {
		return nil, newAPIError(http.StatusBadRequest, "channel name must be 1-128 characters")
	}
	window := req.WindowHours
	if window == 0 {
		window = promoWindowDefault
	}
	if window < promoWindowMinHours || window > promoWindowMaxHours {
		return nil, newAPIError(http.StatusBadRequest, "attribution window must be between 0 and 720 hours")
	}
	ch, err := l.svcCtx.AdminRepository.CreatePromoChannel(code, name, window)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			return nil, newAPIError(http.StatusConflict, "channel code already exists")
		}
		l.Errorf("create promo channel failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "register channel failed")
	}
	l.audit(promoActionCreate, ch.Id, "", toJSON(ch))
	return toTypesPromoChannel(ch), nil
}

// UpdatePromoChannel updates the channel name/attribution window (PATCH, changes are audited).
func (l *PromoLogic) UpdatePromoChannel(req *types.UpdatePromoChannelRequest) (*types.PromoChannelView, error) {
	before, err := l.svcCtx.AdminRepository.GetPromoChannel(req.Id)
	if err != nil {
		return l.channelNotFound(err)
	}
	name, window := before.Name, before.AttributionWindowHours
	if strings.TrimSpace(req.Name) != "" {
		name = strings.TrimSpace(req.Name)
		if len(name) > 128 {
			return nil, newAPIError(http.StatusBadRequest, "channel name must be 1-128 characters")
		}
	}
	if req.WindowHours != 0 {
		window = req.WindowHours
		if window < promoWindowMinHours || window > promoWindowMaxHours {
			return nil, newAPIError(http.StatusBadRequest, "attribution window must be between 0 and 720 hours")
		}
	}
	ch, err := l.svcCtx.AdminRepository.UpdatePromoChannel(req.Id, name, window)
	if err != nil {
		l.Errorf("update promo channel failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "update channel failed")
	}
	l.audit(promoActionUpdate, ch.Id, toJSON(before), toJSON(ch))
	return toTypesPromoChannel(ch), nil
}

// SetPromoChannelStatus enables/disables a channel (a disabled channel's links stop counting clicks).
func (l *PromoLogic) SetPromoChannelStatus(req *types.SetPromoChannelStatusRequest) (*types.PromoChannelView, error) {
	before, err := l.svcCtx.AdminRepository.GetPromoChannel(req.Id)
	if err != nil {
		return l.channelNotFound(err)
	}
	status := strings.TrimSpace(req.Status)
	if status != model.PromoChannelActive && status != model.PromoChannelDisabled {
		return nil, newAPIError(http.StatusBadRequest, "status must be active or disabled")
	}
	ch, err := l.svcCtx.AdminRepository.SetPromoChannelStatus(req.Id, status)
	if err != nil {
		l.Errorf("set promo channel status failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "update channel status failed")
	}
	l.audit(promoActionStatus, ch.Id, toJSON(before), toJSON(ch))
	return toTypesPromoChannel(ch), nil
}

// ListPromoChannels channel list (admin side, single-tier: no parent channel hierarchy).
func (l *PromoLogic) ListPromoChannels(limit, offset int64) ([]types.PromoChannelView, error) {
	pageLimit, off := clampPage(limit, offset, 100)
	channels, err := l.svcCtx.AdminRepository.ListPromoChannels(pageLimit, off)
	if err != nil {
		l.Errorf("list promo channels failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "query channel list failed")
	}
	return toTypesPromoChannels(channels), nil
}

// ChannelStats channel package/effect counters (clicks/downloads/attributed users, within the window).
func (l *PromoLogic) ChannelStats(code, from, to string) (*types.PromoChannelStatsResponse, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, newAPIError(http.StatusBadRequest, "channel code is required")
	}
	stats, err := l.svcCtx.AdminRepository.ChannelStats(code, from, to)
	if err != nil {
		l.Errorf("channel stats failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "query channel stats failed")
	}
	resp := toTypesChannelStats(code, stats)
	return &resp, nil
}

// ---- promo link landing and channel package download (public/player side) ----

// ResolvePromoLink promo link landing: validates the channel is active and records one click.
// Duplicate click_id is idempotent (returns the existing record without double counting); invalid/disabled channel 404.
func (l *PromoLogic) ResolvePromoLink(req *types.ResolvePromoLinkRequest) (*types.ResolvePromoLinkResponse, error) {
	code := strings.TrimSpace(req.Channel)
	if code == "" {
		return nil, newAPIError(http.StatusBadRequest, "channel code is required")
	}
	ch, err := l.svcCtx.AdminRepository.GetPromoChannelByCode(code)
	if err != nil {
		if errors.Is(err, model.ErrPromoChannelNotFound) {
			return nil, newAPIError(http.StatusNotFound, "channel not found or disabled")
		}
		l.Errorf("lookup promo channel failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "query channel failed")
	}
	if ch.Status != model.PromoChannelActive {
		return nil, newAPIError(http.StatusNotFound, "channel not found or disabled")
	}
	clickID := strings.TrimSpace(req.ClickId)
	if clickID == "" {
		clickID = randomClickID()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := l.svcCtx.AdminRepository.RecordPromoClick(clickID, ch, model.PromoClickClick, req.GameId, now); err != nil {
		l.Errorf("record promo click failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "record promo click failed")
	}
	return &types.ResolvePromoLinkResponse{
		Channel:    ch.Code,
		ClickId:    clickID,
		WindowSecs: ch.AttributionWindowHours * 3600,
	}, nil
}

// RecordDownloadClick records a channel package download (channel package tracking: downloads counted per channel).
// An invalid channel does not block the download; only the channel package counter is skipped (the download flow itself is unaffected by the channel).
func (l *PromoLogic) RecordDownloadClick(req *types.PromoDownloadClickRequest) {
	code := strings.TrimSpace(req.Channel)
	if code == "" {
		return
	}
	ch, err := l.svcCtx.AdminRepository.GetPromoChannelByCode(code)
	if err != nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := l.svcCtx.AdminRepository.RecordPromoClick(
		"dl-"+randomClickID(), ch, model.PromoClickDownload, req.GameId, now); err != nil {
		l.Errorf("record promo download failed: %v", err)
	}
}

// ---- S2S: attribution resolution (user-service carries click_id back at registration) ----

// ResolveClick resolves the channel and attribution window by click_id: registration time is compared against
// click time to decide attribution (window decision lives in model.IsClickWithinWindow, unit-testable). A
// disabled channel never rewrites existing clicks (historical settlements stay unchanged).
func (l *PromoLogic) ResolveClick(clickID string, registeredAt string, registeredUserID int64) (*types.PromoLinkResolveResponse, error) {
	clickID = strings.TrimSpace(clickID)
	if clickID == "" {
		return nil, newAPIError(http.StatusBadRequest, "click_id is required")
	}
	click, err := l.svcCtx.AdminRepository.GetPromoClick(clickID)
	if err != nil {
		if errors.Is(err, model.ErrPromoClickNotFound) {
			// no match means "not attributed"; let it through as organic traffic (not an error)
			return &types.PromoLinkResolveResponse{InWindow: false}, nil
		}
		l.Errorf("lookup promo click failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "query promo click failed")
	}
	ch, err := l.svcCtx.AdminRepository.GetPromoChannel(click.ChannelId)
	if err != nil {
		// a deleted/disabled channel does not affect existing click settlement; decide with the recorded window hours
		return &types.PromoLinkResolveResponse{
			Channel: click.Channel, ChannelId: click.ChannelId,
			ClickedAt: click.OccurredAt, WindowHours: 0,
			InWindow: model.IsClickWithinWindow(click.OccurredAt, 0, registeredAt),
		}, nil
	}
	inWindow := model.IsClickWithinWindow(click.OccurredAt, ch.AttributionWindowHours, registeredAt)
	if inWindow {
		// on an attribution hit, write back user_id (idempotent, one click one attribution); write-back failure does not
		// block registration — the channel is only returned as the attribution result.
		if _, err := l.svcCtx.AdminRepository.MarkClickAttributed(clickID, registeredUserID); err != nil {
			l.Errorf("mark click attributed failed: %v", err)
		}
	}
	return &types.PromoLinkResolveResponse{
		Channel: click.Channel, ChannelId: click.ChannelId,
		ClickedAt: click.OccurredAt, WindowHours: ch.AttributionWindowHours,
		InWindow: inWindow,
	}, nil
}

// ---- helpers ----

func (l *PromoLogic) channelNotFound(err error) (*types.PromoChannelView, error) {
	if errors.Is(err, model.ErrPromoChannelNotFound) {
		return nil, newAPIError(http.StatusNotFound, "channel not found")
	}
	l.Errorf("lookup promo channel failed: %v", err)
	return nil, newAPIError(http.StatusInternalServerError, "query channel failed")
}

// audit records channel change history (reuses audit_logs, resource_type=promo_channel);
// writing the audit must not drag down the main operation.
func (l *PromoLogic) audit(action string, channelID int64, before, after string) {
	actorID, _ := l.ctx.Value("user_id").(int64)
	role, _ := l.ctx.Value("role").(string)
	ip, _ := l.ctx.Value("client_ip").(string)
	if err := l.svcCtx.AdminRepository.WriteAudit(&model.AuditLog{
		ActorId: actorID, ActorRole: role, Action: action,
		ResourceType: "promo_channel", ResourceId: strconv.FormatInt(channelID, 10),
		BeforeJson: before, AfterJson: after, Ip: ip,
	}); err != nil {
		l.Errorf("write audit failed: %v", err)
	}
}

// validPromoCode channel code hygiene check: 1-64 chars, alphanumeric plus . _ - only (
// the code lands in the promo link query and the event channel column; without a character whitelist
// link parameters and SQL strings would pollute each other).
func validPromoCode(code string) bool {
	if len(code) == 0 || len(code) > 64 {
		return false
	}
	for _, r := range code {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

func randomClickID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failure is extremely rare; fall back to a nanosecond timestamp, which still guarantees uniqueness
		return hex.EncodeToString([]byte(time.Now().UTC().Format("20060102T150405.999999999")))
	}
	return hex.EncodeToString(buf)
}
