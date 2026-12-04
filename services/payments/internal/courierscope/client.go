package courierscope

// spawn_game_id → courier scope resolution client (GP-202 integration gap
// fix): the X-Courier-Game-Id / X-Courier-Env headers payments sends to
// Courier must be the mapped courier_game_id + env (matching the scope bound
// to the Courier token the client obtained via GP-201); never send the spawn
// game id as a Courier scope — a live walkthrough confirmed sending the spawn
// id always fails with 502 "auth: token scope mismatch". The sole authority
// for the mapping is courier-adapter's courier_game_mapping (integration
// design §2.1); this client resolves via its S2S endpoint
// GET /internal/games/:id/mapping (X-Internal-Token, fail-closed).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// ErrMappingNotFound the game has no Courier mapping configured (payment
// wiring not set up).
var ErrMappingNotFound = errors.New("courier mapping not found")

// Scope resolution result: the X-Courier-Game-Id / X-Courier-Env values to use
// when calling Courier, plus the GP-002 capability bits
// (login/payment/download/support, consumers gate fail-closed).
type Scope struct {
	CourierGameId string
	Env           string
	Login         bool
	Payment       bool
	Download      bool
	Support       bool
}

// Client client for the courier-adapter internal mapping endpoint.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewClient(baseURL, token string, timeout time.Duration) *Client {
	return &Client{
		baseURL: baseURL,
		token:   token,
		http:    &http.Client{Timeout: timeout},
	}
}

type mappingResponse struct {
	CourierGameId string `json:"courierGameId"`
	Env           string `json:"env"`
	Capabilities  struct {
		Login    bool `json:"login"`
		Payment  bool `json:"payment"`
		Download bool `json:"download"`
		Support  bool `json:"support"`
	} `json:"capabilities"`
}

// Resolve resolves the courier scope by spawn_game_id. 404 = the game is unmapped.
func (c *Client) Resolve(spawnGameID string) (*Scope, error) {
	req, err := http.NewRequest(http.MethodGet,
		c.baseURL+"/internal/games/"+url.PathEscape(spawnGameID)+"/mapping", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Internal-Token", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrMappingNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("courier-adapter mapping: HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var m mappingResponse
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("courier-adapter mapping response is not JSON: %w", err)
	}
	if m.CourierGameId == "" || m.Env == "" {
		return nil, fmt.Errorf("courier-adapter mapping response missing courierGameId/env: %s", string(raw))
	}
	return &Scope{
		CourierGameId: m.CourierGameId,
		Env:           m.Env,
		Login:         m.Capabilities.Login,
		Payment:       m.Capabilities.Payment,
		Download:      m.Capabilities.Download,
		Support:       m.Capabilities.Support,
	}, nil
}
