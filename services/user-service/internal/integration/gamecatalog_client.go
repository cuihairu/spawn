package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tappi/tappi/pkg/resilience"
)

type Recommendation struct {
	Id         string   `json:"id"`
	Title      string   `json:"title"`
	CoverImage string   `json:"cover_image"`
	Genres     []string `json:"genres"`
	Platforms  []string `json:"platforms"`
	Score      float64  `json:"score"`
	Tags       []string `json:"tags"`
}

type RecommendationParams struct {
	UserID string
	Genres []string
	Limit  int
}

type GameCatalogClient struct {
	baseURL    string
	httpClient *http.Client
	// internalToken guards the GP-403 channel-attribution S2S endpoint
	// (/internal/promo/clicks/:id/resolve) via X-Internal-Token;
	// empty = attribution is treated as organic traffic.
	internalToken string

	// breaker CLN-004 unified resilience abstraction: circuit breaker for the
	// GetRecommendations read path (default parameters, matching the
	// content-service client). ResolvePromoClick keeps a single attempt (the
	// registration path does not retry; failures count as organic traffic).
	breaker *resilience.Breaker
	// sleep is the backoff sleep injection point (for tests).
	sleep func(time.Duration)
}

func NewGameCatalogClient(baseURL string, timeout time.Duration) *GameCatalogClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = "http://localhost:8890"
	}

	return &GameCatalogClient{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: timeout,
		},
		breaker: resilience.NewBreaker(resilience.DefaultMaxFailures, resilience.DefaultCooldown),
	}
}

func (c *GameCatalogClient) GetRecommendations(ctx context.Context, params RecommendationParams) ([]Recommendation, error) {
	return resilience.Call(ctx, resilience.CallOptions{
		Retry:   resilience.DefaultRetryConfig(),
		Breaker: c.breaker,
		Sleep:   c.sleepOrTimeSleep(),
	}, func(ctx context.Context) ([]Recommendation, error) {
		return c.getRecommendationsOnce(ctx, params)
	})
}

func (c *GameCatalogClient) sleepOrTimeSleep() func(time.Duration) {
	if c.sleep != nil {
		return c.sleep
	}
	return time.Sleep
}

// getRecommendationsOnce performs a single recommendation query (errors are
// classified by resilience: network/5xx/429 are transient and retryable,
// other 4xx are request-side, and contract anomalies count toward the breaker
// without retry).
func (c *GameCatalogClient) getRecommendationsOnce(ctx context.Context, params RecommendationParams) ([]Recommendation, error) {
	endpoint := fmt.Sprintf("%s/games/recommendations", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	if params.UserID != "" {
		query.Set("userId", params.UserID)
	}
	if len(params.Genres) > 0 {
		query.Set("genres", strings.Join(params.Genres, ","))
	}
	if params.Limit > 0 {
		query.Set("limit", strconv.Itoa(params.Limit))
	}
	req.URL.RawQuery = query.Encode()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, resilience.NewError(resilience.KindCanceled, fmt.Sprintf("game catalog request failed: %v", err))
		}
		return nil, resilience.NewError(resilience.KindTransient, fmt.Sprintf("game catalog request failed: %v", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, resilience.NewError(
			resilience.StatusKind(resp.StatusCode),
			fmt.Sprintf("game catalog %d: %s", resp.StatusCode, strings.TrimSpace(string(body))),
		)
	}

	var payload struct {
		Games []Recommendation `json:"games"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, resilience.WrapError(resilience.KindContract, err, fmt.Sprintf("game catalog decode: %v", err))
	}
	return payload.Games, nil
}

// PromoClickResolution GP-403 single-layer channel-attribution resolution
// result (same shape as the game-catalog
// /internal/promo/clicks/:clickId/resolve response): the channel identifier
// and the attribution-window verdict (whether the registration time falls
// inside the window).
type PromoClickResolution struct {
	Channel     string `json:"channel"`
	ChannelId   int64  `json:"channel_id"`
	ClickedAt   string `json:"clicked_at"`
	WindowHours int64  `json:"window_hours"`
	InWindow    bool   `json:"in_window"`
}

// ResolvePromoClick GP-403: at registration, send the promo click identifier
// to game-catalog to resolve the channel attribution (S2S, X-Internal-Token).
// Failure does not block registration (treated as organic traffic;
// attribution is enrichment data, not a registration precondition).
func (c *GameCatalogClient) ResolvePromoClick(ctx context.Context, clickID, registeredAt string, userID int64) (*PromoClickResolution, error) {
	endpoint := fmt.Sprintf("%s/internal/promo/clicks/%s/resolve", c.baseURL, url.PathEscape(clickID))
	body, err := json.Marshal(map[string]any{
		"click_id":      clickID,
		"registered_at": registeredAt,
		"user_id":       userID,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.internalToken != "" {
		req.Header.Set("X-Internal-Token", c.internalToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.ReadAll(io.LimitReader(resp.Body, 512)) // drain the body so the connection can be reused
		return nil, fmt.Errorf("game catalog resolve %d", resp.StatusCode)
	}
	var out PromoClickResolution
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetInternalToken injects the S2S token (used by GP-403 channel-attribution
// resolution).
func (c *GameCatalogClient) SetInternalToken(token string) {
	c.internalToken = token
}
