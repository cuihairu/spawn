package logic

import (
	"context"
	"net/http"

	"github.com/tappi/tappi/services/content-service/internal/httperr"
	"github.com/tappi/tappi/services/content-service/internal/svc"
	"github.com/tappi/tappi/services/content-service/internal/types"
	"github.com/tappi/tappi/services/content-service/model"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateGuideLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateGuideLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateGuideLogic {
	return &CreateGuideLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *CreateGuideLogic) CreateGuide(req *types.CreateGuideRequest) (resp *types.CreateGuideResponse, err error) {
	// Get the current user id and name from the context
	userId, ok := l.ctx.Value("user_id").(int64)
	if !ok || userId == 0 {
		l.Logger.Error("failed to get user id from context")
		return nil, httperr.Unauthorized("authentication failed")
	}

	username, ok := l.ctx.Value("username").(string)
	if !ok || username == "" {
		username = "未知用户" // i18n-keep
	}

	format := normalizeGuideFormat(req.Format)
	if format == "" {
		return &types.CreateGuideResponse{
			Code:    http.StatusBadRequest,
			Message: "content format only supports text or markdown",
		}, nil
	}

	// Fetch the game title from the game-catalog service
	gameTitle := req.GameId // fall back to the game id
	gameInfo, err := l.svcCtx.GameCatalogClient.GetGameById(l.ctx, req.GameId)
	if err != nil {
		l.Logger.Errorw("failed to fetch game info, using game id as title",
			logx.Field("gameId", req.GameId),
			logx.Field("error", err),
		)
	} else {
		gameTitle = gameInfo.Title
	}

	guide := &model.Guide{
		GameId:     req.GameId,
		GameTitle:  gameTitle,
		Title:      req.Title,
		Content:    req.Content,
		Format:     format,
		Summary:    req.Summary,
		CoverImage: req.CoverImage,
		AuthorId:   userId,
		AuthorName: username,
		Tags:       req.Tags,
	}

	created, err := l.svcCtx.GuideRepository.Create(guide)
	if err != nil {
		l.Logger.Errorf("create guide failed: %v", err)
		return &types.CreateGuideResponse{
			Code:    http.StatusInternalServerError,
			Message: "failed to create guide",
		}, nil
	}

	return &types.CreateGuideResponse{
		Code:    http.StatusOK,
		Message: "created successfully",
		Data:    modelGuideToType(created),
	}, nil
}
