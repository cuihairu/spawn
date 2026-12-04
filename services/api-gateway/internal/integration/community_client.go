package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// CommunityPost post fields from the community GET /posts/:id contract (the share card only takes what it displays).
type CommunityPost struct {
	Id         int64  `json:"id"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	AuthorName string `json:"author_name"`
}

// CommunityPostSummary hot post list item (after BFF aggregation field trimming):
// Content is only used gateway-internally to truncate a Summary and is not sent downstream; large fields such as images/tags are not accepted.
type CommunityPostSummary struct {
	Id           int64  `json:"id"`
	TopicId      int64  `json:"topic_id"`
	AuthorId     int64  `json:"author_id"`
	AuthorName   string `json:"author_name"`
	Title        string `json:"title"`
	Content      string `json:"content"`
	Summary      string `json:"-"`
	LikeCount    int64  `json:"like_count"`
	CommentCount int64  `json:"comment_count"`
	CreatedAt    string `json:"created_at"`
}

// CommunityTopicSummary topic list item (aggregation endpoint trimmed shape).
type CommunityTopicSummary struct {
	Id            int64  `json:"id"`
	Name          string `json:"name"`
	PostCount     int64  `json:"post_count"`
	FollowerCount int64  `json:"follower_count"`
	IsOfficial    bool   `json:"is_official"`
}

type CommunityClient struct {
	baseURL    string
	httpClient *http.Client
}

func NewCommunityClient(baseURL string, timeout time.Duration) *CommunityClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &CommunityClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

// GetPost fetches the post detail (public endpoint, no auth); a non-200 status is treated as an error.
func (c *CommunityClient) GetPost(ctx context.Context, id int64) (*CommunityPost, error) {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet, fmt.Sprintf("%s/api/v1/posts/%d", c.baseURL, id), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("community status %d", resp.StatusCode)
	}

	var envelope struct {
		Post CommunityPost `json:"post"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	return &envelope.Post, nil
}

// ListHotPosts fetches the hot post list (public endpoint, no auth): GET /api/v1/posts/hot.
// The list contract returns bare {posts:[...], total}; a non-200 status is treated as an error.
func (c *CommunityClient) ListHotPosts(ctx context.Context, limit int) ([]CommunityPostSummary, error) {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet,
		fmt.Sprintf("%s/api/v1/posts/hot?limit=%d", c.baseURL, limit), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("community status %d", resp.StatusCode)
	}

	var payload struct {
		Posts []CommunityPostSummary `json:"posts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Posts, nil
}

// ListTopics fetches the topic list (public endpoint, no auth): GET /api/v1/topics.
// The list contract returns bare {topics:[...], total}; a non-200 status is treated as an error.
func (c *CommunityClient) ListTopics(ctx context.Context, limit int) ([]CommunityTopicSummary, error) {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet,
		fmt.Sprintf("%s/api/v1/topics?limit=%d&offset=0", c.baseURL, limit), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("community status %d", resp.StatusCode)
	}

	var payload struct {
		Topics []CommunityTopicSummary `json:"topics"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Topics, nil
}
