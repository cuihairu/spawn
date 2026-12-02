package comment

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tappi/tappi/services/community/internal/httperr"
	"github.com/tappi/tappi/services/community/internal/logic/common"
	"github.com/tappi/tappi/services/community/internal/moderation"
	"github.com/tappi/tappi/services/community/internal/svc"
	"github.com/tappi/tappi/services/community/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type CreateCommentLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateCommentLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateCommentLogic {
	return &CreateCommentLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// CreateComment posts a comment on a post (login required): the trimmed body is required; when parent_id is given it
// must reference an existing comment under the same post; the reply-to author's name is denormalized server-side.
// Counting semantics match likes: comment_count only increases, no decrement on delete.
func (l *CreateCommentLogic) CreateComment(req *types.CreateCommentReq) (resp *types.CommentResp, err error) {
	if req == nil || req.Id <= 0 {
		return nil, httperr.BadRequest("post id required")
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return nil, httperr.BadRequest("content required")
	}
	if hit, ok := moderation.FirstHit(l.svcCtx.BlockedWords, content); ok {
		return nil, httperr.BadRequest(fmt.Sprintf("content contains blocked word: %q", hit))
	}

	userId, username, err := common.UserFromContext(l.ctx)
	if err != nil {
		return nil, err
	}

	post, err := l.svcCtx.PostRepo.Get(req.Id)
	if err != nil {
		return nil, err
	}

	replyTo := ""
	parentId := req.ParentId
	var parent *types.Comment
	if parentId > 0 {
		parent, err = l.svcCtx.CommentRepo.GetByID(parentId)
		if err != nil {
			return nil, err
		}
		if parent.PostId != post.Id {
			return nil, httperr.BadRequest("parent comment belongs to another post")
		}
		replyTo = parent.AuthorName
	}

	now := time.Now().UTC().Format(time.RFC3339)
	comment := &types.Comment{
		PostId:            post.Id,
		AuthorId:          userId,
		AuthorName:        username,
		Content:           content,
		ParentId:          parentId,
		ReplyToAuthorName: replyTo,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	id, err := l.svcCtx.CommentRepo.Create(comment)
	if err != nil {
		return nil, err
	}
	comment.Id = id

	if _, err := l.svcCtx.PostRepo.IncrementComments(post.Id); err != nil {
		// A failed counter increment does not roll back the comment itself (reads treat the comments table as truth and can recompute); log only.
		l.Errorf("increment comment count for post %d: %v", post.Id, err)
	}

	// Notifications (write failures do not roll back the comment, log only; unique-key dedup prevents spam):
	// a comment notifies the post author; a reply additionally notifies the reply-to author — when that is the post author only
	// one comment_post notification is sent, to avoid double-pinging.
	if post.AuthorId != userId {
		notif := &types.Notification{
			UserId:    post.AuthorId,
			ActorId:   userId,
			ActorName: username,
			Type:      "comment_post",
			TargetId:  post.Id,
			Content:   "评论了《" + truncateRunes(post.Title, 30) + "》：" + truncateRunes(content, 40), // i18n-keep
			CreatedAt: now,
		}
		if err := l.svcCtx.NotificationRepo.Create(notif); err != nil {
			l.Errorf("create comment notification for post %d: %v", post.Id, err)
		} else {
			// WS real-time delivery (fire-and-forget; clients treat re-fetching the unread count as source of truth).
			l.svcCtx.Realtime.Publish("notification", []int64{post.AuthorId}, notif)
		}
	}
	if parentId > 0 && parent.AuthorId != userId && parent.AuthorId != post.AuthorId {
		notif := &types.Notification{
			UserId:    parent.AuthorId,
			ActorId:   userId,
			ActorName: username,
			Type:      "reply_comment",
			TargetId:  parent.Id,
			Content:   "回复了你的评论：" + truncateRunes(content, 50), // i18n-keep
			CreatedAt: now,
		}
		if err := l.svcCtx.NotificationRepo.Create(notif); err != nil {
			l.Errorf("create reply notification for comment %d: %v", parent.Id, err)
		} else {
			l.svcCtx.Realtime.Publish("notification", []int64{parent.AuthorId}, notif)
		}
	}

	return &types.CommentResp{Comment: comment}, nil
}

// truncateRunes truncates a string by runes (keeps notification summaries bounded; counts characters, not bytes).
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
