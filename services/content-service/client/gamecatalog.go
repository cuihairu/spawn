package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tappi/tappi/pkg/resilience"
	"github.com/tappi/tappi/services/content-service/internal/metrics"
)

// Default breaker and retry parameters (CLN-004: values lifted to the pkg/resilience defaults).
const (
	defaultMaxAttempts = resilience.DefaultMaxAttempts // max attempts per call (including the first)
	defaultBaseDelay   = resilience.DefaultBaseDelay   // base retry backoff delay
	defaultMaxDelay    = resilience.DefaultMaxDelay    // retry backoff upper bound
	defaultMaxFailures = resilience.DefaultMaxFailures // consecutive-failure breaker threshold
	defaultCooldown    = resilience.DefaultCooldown    // cooldown after the breaker opens
)

// ErrBreakerOpen is the error returned when failing fast because the breaker is open.
var ErrBreakerOpen = errors.New("breaker open, fail fast")

// GameCatalogClient is the game catalog service client.
type GameCatalogClient struct {
	baseURL    string
	httpClient *http.Client
	retry      retryConfig
	breaker    *Breaker
	sleep      func(time.Duration)
	metrics    *clientMetrics
}

// GameInfo holds basic game information.
type GameInfo struct {
	Id         string   `json:"id"`
	Title      string   `json:"title"`
	CoverImage string   `json:"cover_image"`
	Genres     []string `json:"genres"`
	Platforms  []string `json:"platforms"`
}

// responsePayload accommodates two response formats:
//   - what game-catalog actually returns: {"game": {...}} (GET /games/:id)
//   - the legacy format from early docs: {"code": 200, "message": "...", "data": {...}}
//
// Code/Data/Game are pointers to distinguish missing fields from zero values.
type responsePayload struct {
	Code    *int      `json:"code"`
	Message string    `json:"message"`
	Data    *GameInfo `json:"data"`
	Game    *GameInfo `json:"game"`
}

// NewGameCatalogClient creates a game catalog service client (with default breaker and retry parameters).
func NewGameCatalogClient(baseURL string, timeout time.Duration) *GameCatalogClient {
	return newGameCatalogClient(baseURL, timeout, defaultClientOptions())
}

// newGameCatalogClient builds the client, letting tests inject retry parameters, a breaker, and a sleep function.
func newGameCatalogClient(baseURL string, timeout time.Duration, opts clientOptions) *GameCatalogClient {
	opts.retry = opts.retry.Normalize()
	if opts.sleep == nil {
		opts.sleep = time.Sleep
	}
	if opts.breaker == nil {
		opts.breaker = NewBreaker(defaultMaxFailures, defaultCooldown)
	}
	if opts.metrics == nil {
		opts.metrics = defaultMetrics
	}
	// Wire up breaker state metrics (client metrics + service-internal metrics).
	attachBreakerMetrics(opts.breaker, opts.metrics)

	return &GameCatalogClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
		retry:   opts.retry,
		breaker: opts.breaker,
		sleep:   opts.sleep,
		metrics: opts.metrics,
	}
}

// internalStatusOf maps a call result to the status label of the internal metrics.
func internalStatusOf(r resilience.Result) string {
	switch r {
	case resilience.ResultSuccess:
		return "success"
	case resilience.ResultBreakerOpen:
		return "circuit_open"
	case resilience.ResultCanceled:
		return "canceled"
	case resilience.ResultTransient:
		return "transient_error"
	case resilience.ResultBadRequest:
		return "bad_request"
	case resilience.ResultContract:
		return "parse_error"
	default:
		return "unknown_error"
	}
}

// GetGameById fetches game info by game ID.
// Transient errors (network errors, 5xx, 429, business error codes) are retried with exponential backoff;
// the breaker fails fast when open. Failure-fallback semantics (caller uses gameId as title) stay unchanged.
func (c *GameCatalogClient) GetGameById(ctx context.Context, gameId string) (*GameInfo, error) {
	start := time.Now()
	defer func() {
		c.metrics.duration.Observe(time.Since(start).Seconds())
		metrics.GameCatalogClientCallDurationSeconds.WithLabelValues("GetGameById").Observe(time.Since(start).Seconds())
	}()

	game, err := resilience.Call(ctx, resilience.CallOptions{
		Retry:   c.retry,
		Breaker: c.breaker,
		Sleep:   c.sleep,
		OnResult: func(r resilience.Result) {
			c.metrics.requests.WithLabelValues(string(r)).Inc()
			metrics.GameCatalogClientCallsTotal.WithLabelValues("GetGameById", internalStatusOf(r)).Inc()
		},
		OnRetry: func() {
			c.metrics.retries.Inc()
		},
	}, func(ctx context.Context) (*GameInfo, error) {
		return c.getGameByIdOnce(ctx, gameId)
	})
	if errors.Is(err, resilience.ErrBreakerOpen) {
		return nil, ErrBreakerOpen
	}
	if err != nil {
		return nil, err
	}
	return game, nil
}

// getGameByIdOnce issues a single request and returns errors by category.
func (c *GameCatalogClient) getGameByIdOnce(ctx context.Context, gameId string) (*GameInfo, error) {
	url := fmt.Sprintf("%s/games/%s", c.baseURL, gameId)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, resilience.NewError(kindCanceled, fmt.Sprintf("create request failed: %v", err))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// Caller context canceled/timed out: not a service fault.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, resilience.NewError(kindCanceled, fmt.Sprintf("request failed: %v", err))
		}
		return nil, resilience.NewError(kindTransient, fmt.Sprintf("request failed: %v", err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		// Body read failures usually mean a broken connection; transient.
		return nil, resilience.NewError(kindTransient, fmt.Sprintf("read response failed: %v", err))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, resilience.NewError(
			statusKind(resp.StatusCode),
			fmt.Sprintf("request failed, status: %d, body: %s", resp.StatusCode, string(body)),
		)
	}

	var payload responsePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, resilience.NewError(kindContract, fmt.Sprintf("parse response failed: %v", err))
	}

	if payload.Code != nil && *payload.Code != http.StatusOK {
		return nil, resilience.NewError(kindTransient, fmt.Sprintf("get game info failed: %s", payload.Message))
	}

	if payload.Game != nil {
		return payload.Game, nil
	}
	if payload.Data != nil {
		return payload.Data, nil
	}

	return nil, resilience.NewError(kindContract, fmt.Sprintf("unrecognized response format: %s", string(body)))
}
