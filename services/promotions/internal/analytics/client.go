// Package analytics delivers platform fact events to data-panel
// /internal/events (GP-402/F24: reward_granted activity grants). event_id is
// derived from "reward_granted:<order>:<activity>", so evaluation replays count
// a grant only once; the amount comes from the order fact (PaidCents), so the
// activity effect metric = the total paid amount of the orders corresponding to
// that activity's grants (activity-driven GMV). Fire-and-forget: delivery
// failures are only logged and never affect the grant main flow; unset BaseURL
// = no-op.
package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/tappi/tappi/services/promotions/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// EventRewardGranted is the activity grant fact (activity_id is the activity effect aggregation key).
const EventRewardGranted = "reward_granted"

// Event is a single fact event (same shape as a data-panel IngestAnalyticsReq.events element).
type Event struct {
	EventId     string `json:"event_id"`
	EventType   string `json:"event_type"`
	UserId      int64  `json:"user_id,optional"`
	GameId      string `json:"game_id,optional"`
	ActivityId  int64  `json:"activity_id,optional"`
	OrderId     string `json:"order_id,optional"`
	AmountCents int64  `json:"amount_cents,optional"`
	// Currency is the GP-402 currency (ISO 4217, e.g. CNY/USD): cross-border
	// multi-currency GMV is bucketed by it; empty = data-panel merges under the
	// platform default currency.
	Currency   string `json:"currency,optional"`
	OccurredAt string `json:"occurred_at,optional"`
}

// Client is the fact event delivery port (never returns errors to the caller).
type Client interface {
	Emit(e Event)
	Enabled() bool
}

type client struct {
	url    string
	token  string
	client *http.Client
	// non-nil outbox = failed deliveries land in the outbox for Relay redelivery (local compensation)
	outbox *model.AnalyticsOutboxModel
}

// NewClient builds the delivery client; an empty baseURL returns no-op (zero
// overhead when the data panel is not deployed). A non-nil outbox enables local
// compensation: enqueue first, then attempt a synchronous first delivery;
// failures stay pending for Relay redelivery (pacing and backoff live on the
// Relay side, and the queue head is immediately scannable).
func NewClient(baseURL, token string, timeoutMs int64, outbox *model.AnalyticsOutboxModel) Client {
	if baseURL == "" {
		return noop{}
	}
	return &client{
		url:    baseURL + "/internal/events",
		token:  token,
		client: &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)},
		outbox: outbox,
	}
}

// Emit delivers synchronously (second-scale timeout): it enqueues to the outbox
// first (idempotent; write failures are only logged and the direct attempt
// still proceeds), then attempts the synchronous first delivery; success marks
// delivered (the Relay stops redelivering), failure leaves it pending for Relay
// redelivery. Synchronous so the trigger path is acceptance-testable (tests
// assert the fact arrived on the data-panel side).
func (c *client) Emit(e Event) {
	body, err := json.Marshal(struct {
		Events []Event `json:"events"`
	}{Events: []Event{e}})
	if err != nil {
		logx.Errorf("analytics emit %s: marshal: %v", e.EventType, err)
		return
	}
	if c.outbox != nil {
		if err := c.outbox.Enqueue(e.EventId, e.EventType, string(body), nowUTC()); err != nil {
			logx.Errorf("analytics emit %s: enqueue outbox: %v", e.EventType, err)
		}
	}
	if err := c.post(body); err != nil {
		logx.Errorf("analytics emit %s: %v", e.EventType, err)
		return
	}
	if c.outbox != nil {
		if err := c.outbox.MarkDelivered(e.EventId, nowUTC()); err != nil {
			logx.Errorf("analytics emit %s: mark delivered: %v", e.EventType, err)
		}
	}
}

// post is the low-level delivery (any 2xx counts as accepted; the data-panel ingestion endpoint is idempotent by event_id).
func (c *client) post(body []byte) error {
	req, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("data-panel returned %d", resp.StatusCode)
	}
	return nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (c *client) Enabled() bool { return true }

type noop struct{}

func (noop) Emit(Event)    {}
func (noop) Enabled() bool { return false }

// UserIDOf converts a platform account string to int64 (non-numeric accounts
// return 0; the event side treats them as anonymous — excluded from retention,
// but still counted toward the activity effect count and GMV).
func UserIDOf(accountId string) int64 {
	id, err := strconv.ParseInt(accountId, 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}
