package logic

import (
	"context"
	"strings"
	"sync"

	"github.com/tappi/tappi/services/api-gateway/internal/svc"
	"github.com/tappi/tappi/services/api-gateway/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// homeFeedLimit bounds: default 5 per group, max 20 (a reasonable upper bound for one screen of aggregation).
const (
	homeFeedDefaultLimit = 5
	homeFeedMaxLimit     = 20
	// homeFeedSummaryRunes hot post summary truncation length (list display shape; the full text still comes from post detail).
	homeFeedSummaryRunes = 60
)

type HomeFeedLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewHomeFeedLogic(ctx context.Context, svcCtx *svc.ServiceContext) *HomeFeedLogic {
	return &HomeFeedLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// HomeFeed BFF phase-two aggregation endpoint: one request concurrently fetches the four
// lists (featured games / hot posts / topics / guides), trimming fields per group (large fields such as body and images are not sent; the body is only truncated into a summary).
// A single upstream failure only degrades that group to an empty list and records it in degraded; it does not cause an overall 5xx.
func (l *HomeFeedLogic) HomeFeed(req *types.HomeFeedRequest) (*types.HomeFeedResponse, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = homeFeedDefaultLimit
	}
	if limit > homeFeedMaxLimit {
		limit = homeFeedMaxLimit
	}

	resp := &types.HomeFeedResponse{
		FeaturedGames: []types.HomeFeedGame{},
		HotPosts:      []types.HomeFeedPost{},
		Topics:        []types.HomeFeedTopic{},
		Guides:        []types.HomeFeedGuide{},
		Degraded:      []string{},
	}

	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	degrade := func(group string, err error) {
		l.Errorf("homefeed group %s degraded: %v", group, err)
		mu.Lock()
		resp.Degraded = append(resp.Degraded, group)
		mu.Unlock()
	}

	wg.Add(4)
	go func() {
		defer wg.Done()
		payload, err := l.svcCtx.GameCatalog.GetFeatured(l.ctx, limit)
		if err != nil {
			degrade("featured_games", err)
			return
		}
		rawGames, _ := payload["games"].([]interface{})
		for _, raw := range rawGames {
			if g, ok := homeFeedGameFromRaw(raw); ok {
				resp.FeaturedGames = append(resp.FeaturedGames, g)
			}
		}
	}()

	go func() {
		defer wg.Done()
		posts, err := l.svcCtx.Community.ListHotPosts(l.ctx, int(limit))
		if err != nil {
			degrade("hot_posts", err)
			return
		}
		for _, p := range posts {
			resp.HotPosts = append(resp.HotPosts, types.HomeFeedPost{
				Id:           p.Id,
				TopicId:      p.TopicId,
				AuthorId:     p.AuthorId,
				AuthorName:   p.AuthorName,
				Title:        p.Title,
				Summary:      summarizeForFeed(p.Content),
				LikeCount:    p.LikeCount,
				CommentCount: p.CommentCount,
				CreatedAt:    p.CreatedAt,
			})
		}
	}()

	go func() {
		defer wg.Done()
		topics, err := l.svcCtx.Community.ListTopics(l.ctx, int(limit))
		if err != nil {
			degrade("topics", err)
			return
		}
		for _, t := range topics {
			resp.Topics = append(resp.Topics, types.HomeFeedTopic{
				Id:            t.Id,
				Name:          t.Name,
				PostCount:     t.PostCount,
				FollowerCount: t.FollowerCount,
				IsOfficial:    t.IsOfficial,
			})
		}
	}()

	go func() {
		defer wg.Done()
		guides, err := l.svcCtx.Content.ListGuides(l.ctx, int(limit))
		if err != nil {
			degrade("guides", err)
			return
		}
		for _, g := range guides {
			resp.Guides = append(resp.Guides, types.HomeFeedGuide{
				Id:         g.Id,
				GameId:     g.GameId,
				GameTitle:  g.GameTitle,
				Title:      g.Title,
				Summary:    g.Summary,
				AuthorName: g.AuthorName,
				Likes:      g.Likes,
				Views:      g.Views,
				CreatedAt:  g.CreatedAt,
			})
		}
	}()

	wg.Wait()
	return resp, nil
}

// homeFeedGameFromRaw picks the trimmed fields from the raw featured-game JSON (map);
// non-map entries are skipped rather than failing the whole group.
func homeFeedGameFromRaw(raw interface{}) (types.HomeFeedGame, bool) {
	m, ok := raw.(map[string]interface{})
	if !ok {
		return types.HomeFeedGame{}, false
	}
	g := types.HomeFeedGame{}
	g.Id, _ = m["id"].(string)
	g.Title, _ = m["title"].(string)
	g.CoverImage, _ = m["cover_image"].(string)
	g.Score, _ = m["score"].(float64)
	g.Genres = stringSliceFromRaw(m["genres"])
	g.Platforms = stringSliceFromRaw(m["platforms"])
	return g, true
}

func stringSliceFromRaw(raw interface{}) []string {
	arr, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// summarizeForFeed compresses post content into a single-line truncated summary; an empty body returns an empty string.
func summarizeForFeed(content string) string {
	oneLine := strings.Join(strings.Fields(content), " ")
	runes := []rune(oneLine)
	if len(runes) <= homeFeedSummaryRunes {
		return oneLine
	}
	return string(runes[:homeFeedSummaryRunes]) + "…"
}
