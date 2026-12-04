package design

// DESIGN-001 design-breakdown domain use cases: public reads (category
// aggregation/list/detail/comments), authenticated writes (publish/edit own
// breakdowns, discussion posts/delete own comments), featured slot restricted
// to moderation admins. Content passes the sensitive-word list (same as
// posts); categories are validated against a whitelist.

import (
	"context"
	"strings"
	"time"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/model"
	"github.com/tappi/tappi/services/community/internal/moderation"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	designTitleMax   = 64
	designSectionMax = 8000 // per-section limit (plain text; frontend renders per section)
	designCommentMax = 500
)

type DesignLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDesignLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DesignLogic {
	return &DesignLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Categories is the category entry point (public read; whitelist order,
// includes categories with 0 rows).
func (l *DesignLogic) Categories() (*types.DesignCategoriesResp, error) {
	rows, err := l.svcCtx.DesignRepo.Categories()
	if err != nil {
		return nil, httperr.Internal("failed to aggregate categories")
	}
	cats := make([]types.DesignCategoryRow, 0, len(rows))
	for _, r := range rows {
		cats = append(cats, types.DesignCategoryRow{Category: r.Category, Count: r.Count})
	}
	return &types.DesignCategoriesResp{Categories: cats}, nil
}

// List returns the breakdown list (public read; category/featured filters,
// paged). List entries drop the full-text section fields and return only
// summaries — the list endpoint never sends full text.
func (l *DesignLogic) List(req *types.DesignListReq) (*types.DesignListResp, error) {
	limit := req.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	rows, total, err := l.svcCtx.DesignRepo.List(req.Category, req.Featured, limit, offset)
	if err != nil {
		return nil, httperr.Internal("failed to query breakdown list")
	}
	items := make([]types.DesignBreakdown, 0, len(rows))
	for _, r := range rows {
		items = append(items, types.DesignBreakdown{
			Id: r.Id, GameTitle: r.GameTitle, Category: r.Category, Summary: r.Summary,
			AuthorId: r.AuthorId, AuthorName: r.AuthorName, Featured: r.Featured,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
	}
	return &types.DesignListResp{Items: items, Total: total}, nil
}

// Get returns the breakdown detail (public read, full text).
func (l *DesignLogic) Get(id int64) (*types.DesignDetailResp, error) {
	if id <= 0 {
		return nil, httperr.BadRequest("invalid id")
	}
	b, err := l.svcCtx.DesignRepo.Get(id)
	if err != nil {
		return nil, httperr.NotFound("breakdown not found")
	}
	return &types.DesignDetailResp{Breakdown: toType(b)}, nil
}

// Create publishes a breakdown (any signed-in user; title/category required,
// category validated against the whitelist; passes the sensitive-word list).
func (l *DesignLogic) Create(req *types.DesignCreateReq) (*types.DesignDetailResp, error) {
	userId, username, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	if err := validateDesign(req); err != nil {
		return nil, err
	}
	if hit, ok := moderation.FirstHit(l.svcCtx.BlockedWords, designSearchText(req)); ok {
		return nil, httperr.BadRequest("content contains a blocked word: " + hit)
	}
	id, err := l.svcCtx.DesignRepo.Create(&model.DesignBreakdown{
		GameTitle: req.GameTitle, Category: req.Category, Summary: req.Summary,
		CoreLoop: req.CoreLoop, Progression: req.Progression, Economy: req.Economy,
		Combat: req.Combat, GrowthLines: req.GrowthLines, Social: req.Social,
		Monetization: req.Monetization, Fairness: req.Fairness,
		WorthStealing: req.WorthStealing, Pitfalls: req.Pitfalls, Sources: req.Sources,
		AuthorId: userId, AuthorName: username,
	})
	if err != nil {
		return nil, httperr.Internal("failed to publish breakdown")
	}
	b, err := l.svcCtx.DesignRepo.Get(id)
	if err != nil {
		return nil, httperr.Internal("failed to read back breakdown")
	}
	return &types.DesignDetailResp{Breakdown: toType(b)}, nil
}

// Update edits a breakdown (author only; non-authors get 404 so
// editability is not leaked).
func (l *DesignLogic) Update(req *types.DesignUpdateReq) (*types.DesignDetailResp, error) {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	if req.Id <= 0 {
		return nil, httperr.BadRequest("invalid id")
	}
	if err := validateDesign(&req.DesignCreateReq); err != nil {
		return nil, err
	}
	if hit, ok := moderation.FirstHit(l.svcCtx.BlockedWords, designSearchText(&req.DesignCreateReq)); ok {
		return nil, httperr.BadRequest("content contains a blocked word: " + hit)
	}
	if err := l.svcCtx.DesignRepo.Update(req.Id, userId, &model.DesignBreakdown{
		GameTitle: req.GameTitle, Category: req.Category, Summary: req.Summary,
		CoreLoop: req.CoreLoop, Progression: req.Progression, Economy: req.Economy,
		Combat: req.Combat, GrowthLines: req.GrowthLines, Social: req.Social,
		Monetization: req.Monetization, Fairness: req.Fairness,
		WorthStealing: req.WorthStealing, Pitfalls: req.Pitfalls, Sources: req.Sources,
	}); err != nil {
		return nil, httperr.NotFound("breakdown not found")
	}
	b, err := l.svcCtx.DesignRepo.Get(req.Id)
	if err != nil {
		return nil, httperr.Internal("failed to read back breakdown")
	}
	return &types.DesignDetailResp{Breakdown: toType(b)}, nil
}

// SetFeatured sets the featured slot (moderation admins only, idempotent).
func (l *DesignLogic) SetFeatured(req *types.DesignFeatureReq) error {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return err
	}
	if req.Id <= 0 {
		return httperr.BadRequest("invalid id")
	}
	if !l.svcCtx.IsAdmin(userId) {
		return httperr.Forbidden("admin permission required")
	}
	return l.svcCtx.DesignRepo.SetFeatured(req.Id, req.Featured)
}

// AddComment posts to the discussion (signed in; passes the sensitive-word list).
func (l *DesignLogic) AddComment(req *types.DesignCommentCreateReq) (*types.DesignComment, error) {
	userId, username, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}
	content := strings.TrimSpace(req.Content)
	if content == "" || len([]rune(content)) > designCommentMax {
		return nil, httperr.BadRequest("comment must be 1-500 characters")
	}
	if _, err := l.svcCtx.DesignRepo.Get(req.BreakdownId); err != nil {
		return nil, httperr.NotFound("breakdown not found")
	}
	if hit, ok := moderation.FirstHit(l.svcCtx.BlockedWords, content); ok {
		return nil, httperr.BadRequest("content contains a blocked word: " + hit)
	}
	id, err := l.svcCtx.DesignRepo.AddComment(&model.DesignComment{
		BreakdownId: req.BreakdownId, AuthorId: userId, AuthorName: username, Content: content,
	})
	if err != nil {
		return nil, httperr.Internal("failed to post comment")
	}
	return &types.DesignComment{
		Id: id, BreakdownId: req.BreakdownId, AuthorId: userId,
		AuthorName: username, Content: content,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// ListComments lists discussion comments (public read).
func (l *DesignLogic) ListComments(req *types.DesignCommentsReq) (*types.DesignCommentsResp, error) {
	limit := req.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := l.svcCtx.DesignRepo.ListComments(req.BreakdownId, limit, offset)
	if err != nil {
		return nil, httperr.Internal("failed to query comments")
	}
	out := make([]types.DesignComment, 0, len(rows))
	for _, r := range rows {
		out = append(out, types.DesignComment{
			Id: r.Id, BreakdownId: r.BreakdownId, AuthorId: r.AuthorId,
			AuthorName: r.AuthorName, Content: r.Content, CreatedAt: r.CreatedAt,
		})
	}
	return &types.DesignCommentsResp{Comments: out}, nil
}

// DeleteComment deletes the user's own comment (other people's comments
// report not found).
func (l *DesignLogic) DeleteComment(req *types.DesignCommentDeleteReq) error {
	userId, _, err := common.UserFromContext(l.ctx)
	if err != nil {
		return err
	}
	if req.CommentId <= 0 {
		return httperr.BadRequest("invalid comment id")
	}
	if err := l.svcCtx.DesignRepo.DeleteComment(req.CommentId, userId); err != nil {
		return httperr.NotFound("comment not found")
	}
	return nil
}

// validateDesign is the create/update shared validation: title and category
// required, category whitelist, per-section length cap.
func validateDesign(req *types.DesignCreateReq) error {
	title := strings.TrimSpace(req.GameTitle)
	if title == "" || len([]rune(title)) > designTitleMax {
		return httperr.BadRequest("game title must be 1-64 characters")
	}
	req.GameTitle = title
	if !model.ValidDesignCategory(req.Category) {
		return httperr.BadRequest("category must be one of " + strings.Join(model.DesignCategories, "/"))
	}
	for _, sec := range []string{req.Summary, req.CoreLoop, req.Progression, req.Economy,
		req.Combat, req.GrowthLines, req.Social, req.Monetization, req.Fairness,
		req.WorthStealing, req.Pitfalls, req.Sources} {
		if len([]rune(sec)) > designSectionMax {
			return httperr.BadRequest("section content too long")
		}
	}
	return nil
}

// designSearchText concatenates all text sections for the sensitive-word scan.
func designSearchText(req *types.DesignCreateReq) string {
	return req.GameTitle + " " + req.Summary + " " + req.CoreLoop + " " + req.Progression +
		" " + req.Economy + " " + req.Combat + " " + req.GrowthLines + " " + req.Social +
		" " + req.Monetization + " " + req.Fairness + " " + req.WorthStealing +
		" " + req.Pitfalls + " " + req.Sources
}

func toType(b *model.DesignBreakdown) types.DesignBreakdown {
	return types.DesignBreakdown{
		Id: b.Id, GameTitle: b.GameTitle, Category: b.Category, Summary: b.Summary,
		CoreLoop: b.CoreLoop, Progression: b.Progression, Economy: b.Economy,
		Combat: b.Combat, GrowthLines: b.GrowthLines, Social: b.Social,
		Monetization: b.Monetization, Fairness: b.Fairness, WorthStealing: b.WorthStealing,
		Pitfalls: b.Pitfalls, Sources: b.Sources, AuthorId: b.AuthorId,
		AuthorName: b.AuthorName, Featured: b.Featured,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
	}
}
