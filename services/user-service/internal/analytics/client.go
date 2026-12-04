// Package analytics delivers platform fact events to the data-panel
// /internal/events endpoint (GP-402/F24: register signups, login activity).
// The contract mirrors game-catalog's notify.Publisher: fire-and-forget,
// delivery failures are only logged; an unconfigured BaseURL means no-op
// (zero cost and zero behavior difference in environments without the
// data panel).
package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/user-service/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Event type vocabulary (aligned with the data-panel platform_events table).
const (
	EventRegister = "register"
	EventLogin    = "login"
)

// Event is a single fact event (same shape as one data-panel
// IngestAnalyticsReq.events element).
type Event struct {
	EventId     string `json:"event_id"`
	EventType   string `json:"event_type"`
	UserId      int64  `json:"user_id,optional"`
	GameId      string `json:"game_id,optional"`
	ActivityId  int64  `json:"activity_id,optional"`
	OrderId     string `json:"order_id,optional"`
	AmountCents int64  `json:"amount_cents,optional"`
	// Channel GP-403 channel identifier (attributed from the promo link at
	// registration; empty = organic traffic).
	Channel    string `json:"channel,optional"`
	OccurredAt string `json:"occurred_at,optional"`
}

// Client is the fact-event delivery port (never returns errors to callers).
type Client interface {
	Emit(e Event)
	// EmitAsync is fire-and-forget for hot paths such as login, so a slow or
	// down data-panel never slows the login response (the timeout only
	// affects this goroutine).
	EmitAsync(e Event)
	// Enabled lets trigger paths skip fact assembly.
	Enabled() bool
}

type client struct {
	url    string
	token  string
	client *http.Client
	// outbox non-nil = failed deliveries land in the outbox first for the
	// Relay to retry (local compensation)
	outbox *model.AnalyticsOutboxModel
}

// NewClient builds the delivery client; an empty baseURL returns a no-op
// (zero cost when the data panel is not deployed). A non-nil outbox enables
// local compensation: enqueue first, then a synchronous first attempt;
// failures stay pending for the Relay to retry (cadence and backoff live on
// the Relay side; the first queue row is immediately scannable).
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

// Emit delivers synchronously (3s-scale timeout): write to the outbox first
// (idempotent; write failures are only logged and the direct attempt still
// runs), then the synchronous first attempt; success marks delivered (the
// Relay stops retrying), failure leaves pending for the Relay to retry.
// Synchronous so trigger paths are acceptance-testable (tests assert the
// data-panel side received the fact).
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

// post is the low-level delivery (2xx counts as accepted; the data-panel
// ingest is idempotent by event_id).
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

// EmitAsync delivers asynchronously (login hot path): the event is a value
// copy, so callers may keep reusing its fields.
func (c *client) EmitAsync(e Event) {
	go c.Emit(e)
}

func (c *client) Enabled() bool { return true }

type noop struct{}

func (noop) Emit(Event)      {}
func (noop) EmitAsync(Event) {}
func (noop) Enabled() bool   { return false }
