package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// GuideSummary guide list item (after BFF aggregation field trimming):
// only what the list display needs is kept, dropping large fields such as content/tags/cover_image.
type GuideSummary struct {
	Id         int64  `json:"id"`
	GameId     string `json:"game_id"`
	GameTitle  string `json:"game_title"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	AuthorName string `json:"author_name"`
	Likes      int64  `json:"likes"`
	Views      int64  `json:"views"`
	CreatedAt  string `json:"created_at"`
}

type ContentClient struct {
	baseURL    string
	httpClient *http.Client
}

func NewContentClient(baseURL string, timeout time.Duration) *ContentClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &ContentClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

// ListGuides fetches the published guide list (public endpoint, no auth):
// GET /api/v1/guides?page=1&page_size=N, contracted as HTTP 200 + a {code,message,data,total,page}
// business envelope, where code != 200 means a business failure.
func (c *ContentClient) ListGuides(ctx context.Context, limit int) ([]GuideSummary, error) {
	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet,
		fmt.Sprintf("%s/api/v1/guides?page=1&page_size=%d", c.baseURL, limit), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("content status %d", resp.StatusCode)
	}

	var envelope struct {
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Data    []GuideSummary `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	if envelope.Code != 200 {
		return nil, fmt.Errorf("content code %d: %s", envelope.Code, envelope.Message)
	}
	return envelope.Data, nil
}
