package courierdownload

// GP-002 mapping download capability query client: before a game-catalog controlled
// package download, query courier-adapter via S2S GET /internal/games/:id/mapping
// (X-Internal-Token) whether the game has the "platform package download" capability
// enabled (capabilities are enabled on demand, decoupled from partner tags,
// see courier-integration-design §2.1). With BaseURL unconfigured, NewClient returns
// nil and the caller treats it as a no-op (ungated, keeps existing download behavior) —
// an unwired deployment must not break existing downloads over the new dependency.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// ErrMappingNotFound the game has no Courier mapping configured (not onboarded).
var ErrMappingNotFound = errors.New("courier mapping not found")

// Client is a client for the courier-adapter internal mapping endpoint.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient returns nil when baseURL is empty (unwired = caller-side no-op).
func NewClient(baseURL, token string, timeout time.Duration) *Client {
	if baseURL == "" {
		return nil
	}
	return &Client{
		baseURL: baseURL,
		token:   token,
		http:    &http.Client{Timeout: timeout},
	}
}

type mappingResponse struct {
	Capabilities struct {
		Download bool `json:"download"`
	} `json:"capabilities"`
}

// DownloadEnabled queries whether the game has the platform package download
// capability enabled. 404 (unmapped) = false without error (not onboarded means not
// enabled); non-200 = error (caller fails closed).
func (c *Client) DownloadEnabled(spawnGameID string) (bool, error) {
	req, err := http.NewRequest(http.MethodGet,
		c.baseURL+"/internal/games/"+url.PathEscape(spawnGameID)+"/mapping", nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("X-Internal-Token", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("courier-adapter mapping: HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var m mappingResponse
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, fmt.Errorf("courier-adapter mapping response is not JSON: %w", err)
	}
	return m.Capabilities.Download, nil
}
