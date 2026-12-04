// Package playeract GP-303 reflow decision source report: a successful game
// session issuance = an account x game player activity fact, reported to
// promotions /internal/player-activity (S2S, X-Internal-Token). The report lands
// in the local outbox first, then the first synchronous delivery; on failure it
// stays pending and the Relay re-delivers -- losing an activity fact would leave
// the player's previous_active at a stale timestamp, overestimating the reflow
// decision gap (misjudged reflow, wrong direction), so it is persisted in outbox
// terms. On the promotions side, activity writes only advance the newer
// timestamp conditionally, so duplicate reports do not change the decision.
package playeract

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/courier-adapter/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Report request body for the player activity report (promotions
// /internal/player-activity contract).
type Report struct {
	AccountId string `json:"account_id"`
	GameId    string `json:"game_id"`
	ActiveAt  string `json:"active_at"`
}

// Reporter player activity reporter (outbox + synchronous first delivery).
type Reporter struct {
	outbox *model.ActivityOutboxModel
	client *Client
}

// NewReporter builds the reporter; an empty baseURL means the promotions
// service is not wired (returns nil, reporting is a no-op, the game session
// main flow is unaffected).
func NewReporter(baseURL, token string, timeoutMs int64, outbox *model.ActivityOutboxModel) *Reporter {
	c := NewClient(baseURL, token, timeoutMs)
	if c == nil {
		return nil
	}
	return &Reporter{outbox: outbox, client: c}
}

// Report reports an activity fact: it lands in the outbox first (idempotent),
// then makes the first synchronous delivery; success marks it delivered,
// failure records attempts and keeps it pending with exponential backoff (the
// Relay continues delivery). The session main flow does not wait for
// re-delivery and is unaffected by whether the report succeeds.
func (r *Reporter) Report(ctx context.Context, accountID, gameID, activeAt string) {
	if r == nil {
		return
	}
	payload, err := json.Marshal(Report{AccountId: accountID, GameId: gameID, ActiveAt: activeAt})
	if err != nil {
		return
	}
	actKey := fmt.Sprintf("act:%s:%s:%s", accountID, gameID, activeAt)
	// Earliest re-delivery time after a failed first attempt (1 minute; the
	// Relay overrides it with exponential backoff based on attempts)
	next := time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	if err := r.outbox.Enqueue(actKey, accountID, gameID, activeAt, string(payload), next); err != nil {
		logx.Errorf("player activity enqueue failed (user %s game %s): %v", accountID, gameID, err)
		return
	}
	if err := r.client.Report(ctx, payload); err != nil {
		// Synchronous first delivery failed: keep it pending (attempts=1),
		// the Relay re-delivers on schedule
		if err2 := r.outbox.MarkFailed(actKey, 1, truncate(err.Error(), 500), next); err2 != nil {
			logx.Errorf("player activity mark failed (key %s): %v", actKey, err2)
		}
		return
	}
	if err := r.outbox.MarkDelivered(actKey, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		logx.Errorf("player activity mark delivered (key %s): %v", actKey, err)
	}
}

// Client HTTP client for the promotions player activity report.
type Client struct {
	baseURL string
	token   string
	hc      *http.Client
}

// NewClient builds the client; an empty baseURL means the promotions service
// is not wired (returns nil).
func NewClient(baseURL, token string, timeoutMs int64) *Client {
	if baseURL == "" {
		return nil
	}
	if timeoutMs <= 0 {
		timeoutMs = 3000
	}
	return &Client{
		baseURL: baseURL,
		token:   token,
		hc:      &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)},
	}
}

// Report reports a single fact synchronously (2xx means accepted; the
// promotions side advances conditionally and idempotently).
func (c *Client) Report(ctx context.Context, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/internal/player-activity", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.token)
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("promotions unreachable: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("promotions player activity endpoint returned %d", resp.StatusCode)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
