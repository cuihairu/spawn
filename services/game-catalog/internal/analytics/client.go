// Package analytics delivers platform fact events to data-panel /internal/events
// (GP-402/F24: download package download). Same contract as notify.Publisher:
// fire-and-forget, delivery failures are only logged and never affect the main
// operation; an unconfigured BaseURL = no-op (zero overhead and zero behavior
// difference in environments where the data panel is not deployed).
package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// EventDownload package download fact (funnel stages: register → active → download → pay).
const EventDownload = "download"

// Event is a single fact event (isomorphic to an element of data-panel IngestAnalyticsReq.events).
type Event struct {
	EventId     string `json:"event_id"`
	EventType   string `json:"event_type"`
	UserId      int64  `json:"user_id,optional"`
	GameId      string `json:"game_id,optional"`
	ActivityId  int64  `json:"activity_id,optional"`
	OrderId     string `json:"order_id,optional"`
	AmountCents int64  `json:"amount_cents,optional"`
	// Channel GP-403 channel identifier (single level, e.g. the channel code of my-app.com).
	Channel    string `json:"channel,optional"`
	OccurredAt string `json:"occurred_at,optional"`
}

// Client is the fact event delivery interface (does not return errors to callers).
type Client interface {
	Emit(e Event)
	// Enabled lets trigger paths skip expensive fact assembly.
	Enabled() bool
}

type client struct {
	url    string
	token  string
	client *http.Client
	// outbox non-nil = failed deliveries land in the outbox first, awaiting Relay redelivery (local compensation)
	outbox *model.AnalyticsOutboxModel
}

// NewClient builds the delivery client; an empty baseURL returns a no-op (zero
// overhead when the data panel is not deployed). A non-nil outbox enables local
// compensation: the event is enqueued first, then a synchronous first delivery
// is attempted; on failure it stays pending for Relay redelivery (cadence and
// backoff live on the Relay side; the queue head is immediately scannable).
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

// Emit delivers synchronously (timeout on the order of 3s): the event first
// lands in the outbox (idempotent; a write failure is only logged and a direct
// delivery is still attempted), then the synchronous first delivery happens;
// success marks it delivered (Relay no longer redelivers), failure leaves it
// pending for Relay redelivery. The synchronous step exists so the trigger
// path is verifiable (tests assert the fact was received on the data-panel side).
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

// post is the low-level delivery (2xx counts as accepted; the data-panel ingest side is idempotent by event_id).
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
