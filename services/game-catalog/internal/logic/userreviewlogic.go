package logic

// GP-401 game reviews (F04): player ratings (1-5 stars, overwrite style), long reviews (one per game),
// review reports (one report per reviewer per review), developer replies (partner-owned games, single official reply).
// Public reads are open only for listed games (same rule as game detail, never leaking the existence of unlisted games);
// admin handling goes through the report queue (dismiss / remove the review).

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/game-catalog/internal/notify"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/internal/types"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Review domain length limits: long review 10-4000 characters (matches the column width), report reason 1-500 characters,
// developer reply 1-2000 characters.
const (
	reviewContentMinRunes = 10
	reviewContentMaxRunes = 4000
	reportReasonMaxRunes  = 500
	devReplyMaxRunes      = 2000
)

type UserReviewLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserReviewLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserReviewLogic {
	return &UserReviewLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserReviewLogic) userID() int64 {
	id, _ := l.ctx.Value("user_id").(int64)
	return id
}

// visibleGame visibility rule for the public review entry points: the game must exist and be listed, else 404
// ("not found" and "not listed" are indistinguishable, never leaking existence).
func (l *UserReviewLogic) visibleGame(gameID string) error {
	g, err := l.svcCtx.GameRepository.Get(gameID)
	if err != nil {
		if errors.Is(err, model.ErrGameNotFound) {
			return newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("query game failed: %v", err)
		return newAPIError(http.StatusInternalServerError, "failed to query game")
	}
	if g.Status != model.GameStatusApproved {
		return newAPIError(http.StatusNotFound, "game not found")
	}
	return nil
}

// Rate player rating (overwrite style; returns the written value and the latest aggregate).
func (l *UserReviewLogic) Rate(req *types.RateGameRequest) (*types.RateGameResponse, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if req.Rating < 1 || req.Rating > 5 {
		return nil, newAPIError(http.StatusBadRequest, "rating must be 1-5 stars")
	}
	if err := l.visibleGame(req.Id); err != nil {
		return nil, err
	}
	if err := l.svcCtx.AdminRepository.UpsertUserRating(req.Id, userID, req.Rating); err != nil {
		l.Errorf("upsert rating game %s user %d failed: %v", req.Id, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "write rating failed")
	}
	summary, err := l.svcCtx.AdminRepository.GetRatingSummary(req.Id)
	if err != nil {
		l.Errorf("query rating summary failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "failed to query rating")
	}
	return &types.RateGameResponse{
		GameId:  req.Id,
		Rating:  req.Rating,
		Summary: types.RatingSummaryView{Average: summary.Average, Count: summary.Count},
	}, nil
}

// validateReviewContent long-review content length rule (counted in runes after trimming leading/trailing whitespace).
func validateReviewContent(content string) (string, error) {
	c := strings.TrimSpace(content)
	n := len([]rune(c))
	if n < reviewContentMinRunes {
		return "", newAPIError(http.StatusBadRequest, "review content must be at least 10 characters")
	}
	if n > reviewContentMaxRunes {
		return "", newAPIError(http.StatusBadRequest, "review content must not exceed 4000 characters")
	}
	return c, nil
}

// CreateReview posts a long review (one per game, duplicate 409; editing an existing review goes through PUT).
func (l *UserReviewLogic) CreateReview(req *types.CreateGameReviewRequest) (*types.UserReviewView, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	content, err := validateReviewContent(req.Content)
	if err != nil {
		return nil, err
	}
	if err := l.visibleGame(req.Id); err != nil {
		return nil, err
	}
	r, err := l.svcCtx.AdminRepository.CreateUserReview(&model.UserReview{
		GameId: req.Id, UserId: userID, Content: content,
	})
	if err != nil {
		if errors.Is(err, model.ErrUserReviewExists) {
			return nil, newAPIError(http.StatusConflict, "already reviewed this game, please edit the existing review instead")
		}
		l.Errorf("create review game %s user %d failed: %v", req.Id, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "publish review failed")
	}
	return toTypesUserReview(r), nil
}

// UpdateReview the author edits their review (someone else's review is treated as not found, never leaking its editability).
func (l *UserReviewLogic) UpdateReview(req *types.UpdateGameReviewRequest) (*types.UserReviewView, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	content, err := validateReviewContent(req.Content)
	if err != nil {
		return nil, err
	}
	current, err := l.svcCtx.AdminRepository.GetUserReview(req.ReviewId)
	if err != nil {
		if errors.Is(err, model.ErrUserReviewNotFound) {
			return nil, newAPIError(http.StatusNotFound, "review not found")
		}
		l.Errorf("get review %d failed: %v", req.ReviewId, err)
		return nil, newAPIError(http.StatusInternalServerError, "query review failed")
	}
	if current.GameId != req.Id || current.UserId != userID || current.DeletedAt != "" {
		return nil, newAPIError(http.StatusNotFound, "review not found")
	}
	updated, err := l.svcCtx.AdminRepository.UpdateUserReview(req.ReviewId, content)
	if err != nil {
		l.Errorf("update review %d failed: %v", req.ReviewId, err)
		return nil, newAPIError(http.StatusInternalServerError, "update review failed")
	}
	// the single query has no rating JOIN: read back the author's current rating to complete the view
	if rating, rerr := l.svcCtx.AdminRepository.GetUserRating(req.Id, userID); rerr == nil {
		updated.Rating = rating
	}
	return toTypesUserReview(updated), nil
}

// ListReviews public long-review list (newest first, with author rating and developer reply).
func (l *UserReviewLogic) ListReviews(req *types.GameReviewListRequest) (*types.GameReviewListResponse, error) {
	if err := l.visibleGame(req.Id); err != nil {
		return nil, err
	}
	limit, offset := clampPage(req.Limit, req.Offset, 100)
	items, total, err := l.svcCtx.AdminRepository.ListUserReviewsByGame(req.Id, limit, offset, req.Sort == "votes")
	if err != nil {
		l.Errorf("list reviews game %s failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "query review failed")
	}
	out := make([]types.UserReviewView, 0, len(items))
	for _, r := range items {
		out = append(out, *toTypesUserReview(r))
	}
	return &types.GameReviewListResponse{Items: out, Total: total, Limit: int64(limit), Offset: int64(offset)}, nil
}

// VoteReview helpful vote on a long review (one vote per user per review, idempotent; repeat votes do not double count). The review
// must belong to the game and not be removed, else 404.
func (l *UserReviewLogic) VoteReview(req *types.VoteGameReviewRequest) (*types.VoteGameReviewResponse, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if err := l.visibleGame(req.Id); err != nil {
		return nil, err
	}
	votes, err := l.svcCtx.AdminRepository.VoteReview(req.Id, req.ReviewId, userID)
	if errors.Is(err, model.ErrUserReviewNotFound) {
		return nil, newAPIError(http.StatusNotFound, "review not found")
	}
	if err != nil {
		l.Errorf("vote review %d user %d failed: %v", req.ReviewId, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "vote failed")
	}
	return &types.VoteGameReviewResponse{ReviewId: req.ReviewId, Votes: votes, Voted: true}, nil
}

// UnvoteReview withdraws a helpful vote (idempotent: returns the latest count even without a prior vote).
func (l *UserReviewLogic) UnvoteReview(req *types.VoteGameReviewRequest) (*types.VoteGameReviewResponse, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	if err := l.visibleGame(req.Id); err != nil {
		return nil, err
	}
	votes, err := l.svcCtx.AdminRepository.UnvoteReview(req.Id, req.ReviewId, userID)
	if errors.Is(err, model.ErrUserReviewNotFound) {
		return nil, newAPIError(http.StatusNotFound, "review not found")
	}
	if err != nil {
		l.Errorf("unvote review %d user %d failed: %v", req.ReviewId, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "unvote failed")
	}
	return &types.VoteGameReviewResponse{ReviewId: req.ReviewId, Votes: votes, Voted: false}, nil
}

// ReportReview reports a long review (idempotent: a repeat report returns the existing record, created=false).
func (l *UserReviewLogic) ReportReview(req *types.ReportGameReviewRequest) (*types.ReportGameReviewResponse, error) {
	userID := l.userID()
	if userID <= 0 {
		return nil, newAPIError(http.StatusUnauthorized, "not logged in")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, newAPIError(http.StatusBadRequest, "report reason must not be empty")
	}
	if len([]rune(reason)) > reportReasonMaxRunes {
		return nil, newAPIError(http.StatusBadRequest, "report reason must not exceed 500 characters")
	}
	if err := l.visibleGame(req.Id); err != nil {
		return nil, err
	}
	current, err := l.svcCtx.AdminRepository.GetUserReview(req.ReviewId)
	if err != nil || current.GameId != req.Id || current.DeletedAt != "" {
		return nil, newAPIError(http.StatusNotFound, "review not found")
	}
	r, created, err := l.svcCtx.AdminRepository.CreateReviewReport(&model.ReviewReport{
		ReviewId: req.ReviewId, GameId: req.Id, ReporterId: userID, Reason: reason,
	})
	if err != nil {
		l.Errorf("create review report review %d user %d failed: %v", req.ReviewId, userID, err)
		return nil, newAPIError(http.StatusInternalServerError, "submit report failed")
	}
	return &types.ReportGameReviewResponse{Id: r.Id, Created: created}, nil
}

// ReplyReview developer reply (partners limited to their own games; single official reply, repeat calls overwrite).
func (l *UserReviewLogic) ReplyReview(req *types.ReplyGameReviewRequest) (*types.UserReviewView, error) {
	partnerID, err := l.partnerIDOf()
	if err != nil {
		return nil, err
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return nil, newAPIError(http.StatusBadRequest, "reply content must not be empty")
	}
	if len([]rune(content)) > devReplyMaxRunes {
		return nil, newAPIError(http.StatusBadRequest, "reply content must not exceed 2000 characters")
	}
	if err := l.ownGameOf(partnerID, req.Id); err != nil {
		return nil, err
	}
	current, err := l.svcCtx.AdminRepository.GetUserReview(req.ReviewId)
	if err != nil || current.GameId != req.Id || current.DeletedAt != "" {
		return nil, newAPIError(http.StatusNotFound, "review not found")
	}
	userID, _ := l.ctx.Value("user_id").(int64)
	updated, err := l.svcCtx.AdminRepository.UpsertDevReply(req.ReviewId, userID, content)
	if err != nil {
		l.Errorf("upsert dev reply review %d failed: %v", req.ReviewId, err)
		return nil, newAPIError(http.StatusInternalServerError, "write reply failed")
	}
	// the single query has no rating JOIN: read back the author's current rating to complete the view
	if rating, rerr := l.svcCtx.AdminRepository.GetUserRating(req.Id, current.UserId); rerr == nil {
		updated.Rating = rating
	}
	l.audit("review_dev_reply", "game_user_review", formatInt(req.ReviewId), toJSON(toTypesUserReview(current)), toJSON(toTypesUserReview(updated)))
	return toTypesUserReview(updated), nil
}

// partnerIDOf returns the partner id bound to the current account; 403 when unbound.
func (l *UserReviewLogic) partnerIDOf() (int64, error) {
	userID := l.userID()
	_, partnerID, err := l.svcCtx.AdminRepository.GetRoleWithPartner(userID)
	if err != nil {
		l.Errorf("query role binding failed: %v", err)
		return 0, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	if partnerID <= 0 {
		return 0, newAPIError(http.StatusForbidden, "current account is not bound to a partner")
	}
	return partnerID, nil
}

// ownGameOf verifies the game belongs to the current partner (active); same semantics as PartnerLogic.ownGame.
func (l *UserReviewLogic) ownGameOf(partnerID int64, gameID string) error {
	ownership, err := l.svcCtx.AdminRepository.GetOwnership(gameID)
	if err != nil {
		if errors.Is(err, model.ErrOwnershipMissing) {
			return newAPIError(http.StatusNotFound, "game not found")
		}
		l.Errorf("query game ownership failed: %v", err)
		return newAPIError(http.StatusInternalServerError, "failed to query game ownership")
	}
	if ownership.PartnerId != partnerID || ownership.Status != model.OwnershipActive {
		return newAPIError(http.StatusForbidden, "this game does not belong to the current partner")
	}
	return nil
}

// audit writes the operation audit (partner/admin actions; failure only logged).
func (l *UserReviewLogic) audit(action, resourceType, resourceID, before, after string) {
	actorID, _ := l.ctx.Value("user_id").(int64)
	role, _ := l.ctx.Value("role").(string)
	ip, _ := l.ctx.Value("client_ip").(string)
	if err := l.svcCtx.AdminRepository.WriteAudit(&model.AuditLog{
		ActorId: actorID, ActorRole: role, Action: action,
		ResourceType: resourceType, ResourceId: resourceID,
		BeforeJson: before, AfterJson: after, Ip: ip,
	}); err != nil {
		l.Errorf("write audit failed: %v", err)
	}
}

func formatInt(v int64) string {
	return strconvFormatInt(v)
}

// ---- admin side: report queue handling ----

// ListReviewReports admin report queue (empty status = all).
func (l *UserReviewLogic) ListReviewReports(req *types.ListReviewReportsRequest) (*types.ReviewReportsListResponse, error) {
	limit, offset := clampPage(req.Limit, req.Offset, 100)
	items, total, err := l.svcCtx.AdminRepository.ListReviewReports(strings.TrimSpace(req.Status), limit, offset)
	if err != nil {
		l.Errorf("list review reports failed: %v", err)
		return nil, newAPIError(http.StatusInternalServerError, "query report queue failed")
	}
	out := make([]types.ReviewReportView, 0, len(items))
	for _, r := range items {
		out = append(out, *toTypesReviewReport(r))
	}
	return &types.ReviewReportsListResponse{Items: out, Total: total}, nil
}

// HandleReviewReport handles a report: dismiss keeps the review; remove deletes the review
// (other pending reports on the same review are closed together, leaving no dangling pending items in the queue). Only pending reports can be handled; already handled 409.
func (l *UserReviewLogic) HandleReviewReport(req *types.HandleReviewReportRequest) (*types.ReviewReportView, error) {
	var status string
	var action string
	switch req.Action {
	case "dismiss":
		status, action = model.ReviewReportDismissed, "review_report_dismiss"
	case "remove":
		status, action = model.ReviewReportResolved, "review_report_remove"
	default:
		return nil, newAPIError(http.StatusBadRequest, "action must be dismiss/remove")
	}
	report, err := l.svcCtx.AdminRepository.GetReviewReport(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrReviewReportNotFound) {
			return nil, newAPIError(http.StatusNotFound, "report not found")
		}
		l.Errorf("get review report %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "query report failed")
	}
	actorID, _ := l.ctx.Value("user_id").(int64)
	ok, err := l.svcCtx.AdminRepository.DecideReviewReportIfPending(req.Id, actorID, status)
	if err != nil {
		l.Errorf("decide review report %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "handle report failed")
	}
	if !ok {
		return nil, newAPIError(http.StatusConflict, "this report has already been handled")
	}
	// GP-401 notification audience for the handling result: remove must capture the review author and the other
	// pending reporters of the same review before deletion/closure (no longer queryable afterwards); when neither is available, degrade silently (no notification, no blocking).
	var authorID int64
	var siblingReporters []int64
	if req.Action == "remove" {
		if review, err := l.svcCtx.AdminRepository.GetUserReview(report.ReviewId); err == nil {
			authorID = review.UserId
		} else if !errors.Is(err, model.ErrUserReviewNotFound) {
			l.Errorf("get review %d for notify failed: %v", report.ReviewId, err)
		}
		if ids, err := l.svcCtx.AdminRepository.ListPendingReportersByReview(report.ReviewId); err == nil {
			siblingReporters = ids
		} else {
			l.Errorf("list pending reporters review %d failed: %v", report.ReviewId, err)
		}
	}
	if req.Action == "remove" {
		if err := l.svcCtx.AdminRepository.DeleteUserReview(report.ReviewId); err != nil {
			l.Errorf("delete review %d failed: %v", report.ReviewId, err)
			return nil, newAPIError(http.StatusInternalServerError, "remove review failed")
		}
		if err := l.svcCtx.AdminRepository.ResolvePendingReportsForReview(report.ReviewId, actorID); err != nil {
			l.Errorf("resolve sibling reports review %d failed: %v", report.ReviewId, err)
		}
	}
	final, err := l.svcCtx.AdminRepository.GetReviewReport(req.Id)
	if err != nil {
		l.Errorf("reload review report %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "query report failed")
	}
	l.audit(action, "review_report", formatInt(req.Id), toJSON(toTypesReviewReport(report)), toJSON(toTypesReviewReport(final)))
	// GP-401 report handling notification loop: dismiss tells reporters the review was kept; remove tells each reporter
	// (including auto-closed same-review ones) the review was removed, and tells the review author. Fire-and-forget;
	// failure is only logged and never rewrites the handling result (same contract as game_launch/game_version).
	if req.Action == "dismiss" {
		l.notifyReviewReportResult(report.ReviewId, distinctPositive([]int64{report.ReporterId}),
			"您的举报已复核：该评价未违反社区规范，评价保留") // i18n-keep
	} else {
		reporters := append([]int64{report.ReporterId}, siblingReporters...)
		l.notifyReviewReportResult(report.ReviewId, distinctPositive(reporters),
			"您的举报已复核：该评价已被移除") // i18n-keep
		l.notifyReviewRemoved(report.ReviewId, authorID)
	}
	return toTypesReviewReport(final), nil
}

// RestoreReview restores a removed review (admin side, platform_admin/operator): clears the soft-delete
// flag back into the public list, keeping content and developer reply intact; already restored/not found → 409/404.
func (l *UserReviewLogic) RestoreReview(req *types.RestoreReviewRequest) (*types.UserReviewView, error) {
	r, err := l.svcCtx.AdminRepository.GetUserReview(req.Id)
	if err != nil {
		if errors.Is(err, model.ErrUserReviewNotFound) {
			return nil, newAPIError(http.StatusNotFound, "review not found")
		}
		l.Errorf("get review %d for restore failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "query review failed")
	}
	if r.DeletedAt == "" {
		return nil, newAPIError(http.StatusConflict, "review not removed, nothing to restore")
	}
	ok, err := l.svcCtx.AdminRepository.RestoreUserReview(req.Id)
	if err != nil {
		l.Errorf("restore review %d failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "restore review failed")
	}
	if !ok {
		// concurrency: already restored by someone else or the row is gone
		return nil, newAPIError(http.StatusConflict, "review already restored or not found")
	}
	updated, err := l.svcCtx.AdminRepository.GetUserReview(req.Id)
	if err != nil {
		l.Errorf("reload review %d after restore failed: %v", req.Id, err)
		return nil, newAPIError(http.StatusInternalServerError, "read review failed")
	}
	l.audit("review_restore", "game_user_review", formatInt(req.Id), toJSON(toTypesUserReview(r)), toJSON(toTypesUserReview(updated)))
	// GP-401 restore notification: tells the author the review was restored (symmetric with the removal notification; no-op when not configured).
	l.notifyReviewRestored(req.Id, updated.UserId)
	return toTypesUserReview(updated), nil
}

// notifyReviewReportResult fans the handling result out to reporters (community /internal/notifications,
// no-op skip when not configured).
func (l *UserReviewLogic) notifyReviewReportResult(reviewId int64, reporters []int64, content string) {
	if !l.svcCtx.Notify.Enabled() || len(reporters) == 0 {
		return
	}
	l.svcCtx.Notify.Publish(notify.Notification{
		UserIds: reporters, Type: "review_report_result", TargetId: reviewId,
		Content: content,
	})
}

// notifyReviewRemoved fans the review-removed notification out to the review author.
func (l *UserReviewLogic) notifyReviewRemoved(reviewId, authorID int64) {
	if !l.svcCtx.Notify.Enabled() || authorID <= 0 {
		return
	}
	l.svcCtx.Notify.Publish(notify.Notification{
		UserIds: []int64{authorID}, Type: "review_removed", TargetId: reviewId,
		Content: "您的评价因收到有效举报，已被移除", // i18n-keep
	})
}

// notifyReviewRestored fans the review-restored notification out to the review author (symmetric with the removal notification).
func (l *UserReviewLogic) notifyReviewRestored(reviewId, authorID int64) {
	if !l.svcCtx.Notify.Enabled() || authorID <= 0 {
		return
	}
	l.svcCtx.Notify.Publish(notify.Notification{
		UserIds: []int64{authorID}, Type: "review_restored", TargetId: reviewId,
		Content: "您被移除的评价已恢复，可在游戏页重新查看", // i18n-keep
	})
}

// distinctPositive deduplicates and drops non-positive user ids (notification audience tolerance: 0/negative ids are not delivered).
func distinctPositive(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
