package analytics

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/services/data-panel/internal/httperr"
	"github.com/tappi/tappi/services/data-panel/internal/logic/common"
	"github.com/tappi/tappi/services/data-panel/internal/model"
	"github.com/tappi/tappi/services/data-panel/internal/svc"
	"github.com/tappi/tappi/services/data-panel/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

const ingestBatchLimit = 500

type IngestLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIngestLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IngestLogic {
	return &IngestLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// CheckInternalToken S2S ingest authentication: X-Internal-Token is strictly compared
// against config; when the configured token is empty, everything is rejected
// (fail-closed, no default secret).
func CheckInternalToken(svcCtx *svc.ServiceContext, presented string) error {
	want := svcCtx.Config.Internal.Token
	if want == "" {
		return httperr.Forbidden("internal ingest disabled")
	}
	if presented == "" || presented != want {
		return httperr.Unauthorized("invalid internal token")
	}
	return nil
}

// Ingest batch ingestion of platform fact events (event_id is idempotent). Fact fields such
// as amount/order are produced by the emitting side; the ingest side only applies a type
// whitelist and field hygiene checks (negative amounts rejected, occurred_at must be parseable).
func (l *IngestLogic) Ingest(req *types.IngestAnalyticsReq) (*types.IngestAnalyticsResp, error) {
	if req == nil || len(req.Events) == 0 {
		return nil, httperr.BadRequest("events required")
	}
	if len(req.Events) > ingestBatchLimit {
		return nil, httperr.BadRequest("too many events in one batch")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	events := make([]*model.AnalyticsEvent, 0, len(req.Events))
	for i := range req.Events {
		in := &req.Events[i]
		eventId := strings.TrimSpace(in.EventId)
		if eventId == "" {
			return nil, httperr.BadRequest("event_id is required")
		}
		if len(eventId) > 64 {
			return nil, httperr.BadRequest("event_id too long")
		}
		if !model.ValidEventType(in.EventType) {
			return nil, httperr.BadRequest("unknown event_type: " + in.EventType)
		}
		if in.UserId < 0 || in.ActivityId < 0 || in.AmountCents < 0 || in.PartnerId < 0 {
			return nil, httperr.BadRequest("user_id/activity_id/amount_cents/partner_id must be non-negative")
		}
		if in.OccurredAt != "" {
			if _, err := time.Parse(time.RFC3339, in.OccurredAt); err != nil {
				return nil, httperr.BadRequest("occurred_at must be RFC3339")
			}
		}
		if len(in.GameId) > 64 {
			return nil, httperr.BadRequest("game_id too long")
		}
		if len(in.OrderId) > 64 {
			return nil, httperr.BadRequest("order_id too long")
		}
		// GP-403 channel identifier: column width 64, trimmed of whitespace (channel codes are
		// registered by the producing side; the ingest side only performs hygiene length checks and
		// keeps no channel whitelist—an empty string means organic traffic).
		channel := strings.TrimSpace(in.Channel)
		if len(channel) > 64 {
			return nil, httperr.BadRequest("channel too long")
		}
		// GP-402 currency: ISO 4217 typically 3 chars, column width 8, trimmed of whitespace;
		// empty = platform default (bucketed by defaultEventCurrency for reconciliation).
		currency := strings.TrimSpace(in.Currency)
		if len(currency) > 8 {
			return nil, httperr.BadRequest("currency too long")
		}
		events = append(events, &model.AnalyticsEvent{
			EventId:     eventId,
			EventType:   in.EventType,
			UserId:      in.UserId,
			GameId:      in.GameId,
			ActivityId:  in.ActivityId,
			OrderId:     in.OrderId,
			AmountCents: in.AmountCents,
			Currency:    currency,
			Channel:     channel,
			PartnerId:   in.PartnerId,
			OccurredAt:  in.OccurredAt,
		})
	}

	accepted, err := l.svcCtx.AnalyticsSvc.IngestEvents(events, now)
	if err != nil {
		return nil, err
	}
	l.Infof("analytics ingest: batch=%d accepted=%d", len(req.Events), accepted)
	return &types.IngestAnalyticsResp{Accepted: int64(accepted)}, nil
}

// adminUserStr extracts the signed-in user ID as a string (for allow-list comparison).
func adminUserStr(ctx context.Context) (string, error) {
	id, _, err := common.UserFromContext(ctx)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(id, 10), nil
}

// requireAnalyticsAdmin unified permission gate for the query domain: not on the AdminUserIds list returns 403.
func requireAnalyticsAdmin(svcCtx *svc.ServiceContext, ctx context.Context) error {
	user, err := adminUserStr(ctx)
	if err != nil {
		return err
	}
	if !svcCtx.IsAnalyticsAdmin(user) {
		return httperr.Forbidden("analytics admin only")
	}
	return nil
}
