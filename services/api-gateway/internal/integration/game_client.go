package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/pkg/resilience"
)

// GameCatalogClient BFF → game-catalog client. CLN-004: the read path uses the unified
// resilience abstraction (pkg/resilience circuit breaker + deterministic exponential backoff retry); the aggregation
// strategy (degrade only the affected group on a single upstream failure) keeps the same logic-layer semantics.
type GameCatalogClient struct {
	baseURL    string
	httpClient *http.Client
	breaker    *resilience.Breaker
	sleep      func(time.Duration) // backoff sleep injection point (for tests)
}

func NewGameCatalogClient(baseURL string, timeout time.Duration) *GameCatalogClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &GameCatalogClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
		breaker: resilience.NewBreaker(resilience.DefaultMaxFailures, resilience.DefaultCooldown),
	}
}

func (c *GameCatalogClient) GetFeatured(ctx context.Context, limit int64) (map[string]interface{}, error) {
	return resilience.Call(ctx, resilience.CallOptions{
		Retry:   resilience.DefaultRetryConfig(),
		Breaker: c.breaker,
		Sleep:   c.sleepOrTimeSleep(),
	}, func(ctx context.Context) (map[string]interface{}, error) {
		return c.getFeaturedOnce(ctx, limit)
	})
}

func (c *GameCatalogClient) sleepOrTimeSleep() func(time.Duration) {
	if c.sleep != nil {
		return c.sleep
	}
	return time.Sleep
}

// getFeaturedOnce performs a single featured-game query (errors classified by resilience kind).
func (c *GameCatalogClient) getFeaturedOnce(ctx context.Context, limit int64) (map[string]interface{}, error) {
	endpoint := fmt.Sprintf("%s/games/featured?limit=%d", c.baseURL, limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, resilience.NewError(resilience.KindCanceled, fmt.Sprintf("create request failed: %v", err))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, resilience.NewError(resilience.KindCanceled, fmt.Sprintf("game catalog request failed: %v", err))
		}
		return nil, resilience.NewError(resilience.KindTransient, fmt.Sprintf("game catalog request failed: %v", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, resilience.NewError(
			resilience.StatusKind(resp.StatusCode),
			fmt.Sprintf("game catalog status %d", resp.StatusCode),
		)
	}

	result := make(map[string]interface{})
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, resilience.WrapError(resilience.KindContract, err, fmt.Sprintf("game catalog decode: %v", err))
	}
	return result, nil
}
