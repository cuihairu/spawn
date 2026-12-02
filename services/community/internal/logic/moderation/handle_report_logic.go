// Code scaffolded by goctl. Safe to edit.
// goctl 1.9.2

package moderation

import (
	"context"
	"net/http"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type HandleReportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewHandleReportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *HandleReportLogic {
	return &HandleReportLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// HandleReport disposes of a report (admins only; only pending reports can be handled):
//   - dismiss: only flips status, content is kept;
//   - resolve: removes content first (post soft-deleted / comment hard-deleted) then sets resolved;
//     if content removal fails, resolved is not recorded.
//
// Status transitions use conditional updates (UPDATE ... WHERE status='pending') for atomic claiming:
// when several admins handle the same report concurrently exactly one succeeds and the rest get 409;
// status is never overwritten and never double-counted.
func (l *HandleReportLogic) HandleReport(req *types.HandleReportReq) (resp *types.CommonResp, err error) {
	if req == nil || req.Id <= 0 {
		return nil, httperr.BadRequest("id required")
	}
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	if !l.svcCtx.IsAdmin(userId) {
		return nil, httperr.Forbidden("admin permission required")
	}

	report, err := l.svcCtx.ReportRepo.GetByID(req.Id)
	if err != nil {
		return nil, err
	}
	if report.Status != "pending" {
		return nil, alreadyHandledConflict()
	}

	switch req.Action {
	case "dismiss":
		ok, err := l.svcCtx.ReportRepo.UpdateStatusIfPending(report.Id, "dismissed", userId)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, alreadyHandledConflict()
		}
	case "resolve":
		if err := l.removeContent(report.TargetType, report.TargetId); err != nil {
			return nil, err
		}
		ok, err := l.svcCtx.ReportRepo.UpdateStatusIfPending(report.Id, "resolved", userId)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, alreadyHandledConflict()
		}
	default:
		return nil, httperr.BadRequest("action must be dismiss or resolve")
	}

	return &types.CommonResp{Code: 0, Message: "report handled"}, nil
}

// alreadyHandledConflict marks a report already handled (or lost in a concurrent race) -> 409.
func alreadyHandledConflict() error {
	return httperr.New(http.StatusConflict, http.StatusConflict, "report already handled")
}

// removeContent removes content by report target type: posts are soft-deleted (status='deleted'),
// comments are hard-deleted. Other types are unsupported today (only these two can be reported).
func (l *HandleReportLogic) removeContent(targetType string, targetId int64) error {
	switch targetType {
	case "post":
		return l.svcCtx.PostRepo.RemoveByModerator(targetId)
	case "comment":
		return l.svcCtx.CommentRepo.Delete(targetId)
	default:
		return httperr.BadRequest("unsupported report target type")
	}
}
