// Package notify delivers business notifications to community /internal/notifications
// (GP-404: settlement-difference dispute review results flowing back to partners).
// Same contract as game-catalog notify: no error is returned to the caller,
// delivery failures are only logged; an unconfigured BaseURL = no-op. Local
// compensation (outbox): enqueue first, then the synchronous first delivery; on
// failure the row stays pending for Relay redelivery (same as game-catalog;
// redelivery safety is guaranteed by the community-side
// UNIQUE(user,actor,type,target) dedup).
package notify

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Notification is a single business notification (fan-out happens on the community side).
type Notification struct {
	UserIds   []int64 `json:"user_ids"`
	Type      string  `json:"type"`
	TargetId  int64   `json:"target_id"`
	Content   string  `json:"content"`
	ActorName string  `json:"actor_name,omitempty"`
}

// Client is the notification delivery port.
type Client interface {
	Publish(n Notification)
	// Enabled lets trigger paths skip expensive audience queries.
	Enabled() bool
}

type client struct {
	url    string
	token  string
	client *http.Client
	// outbox non-nil = failed deliveries are first persisted to the outbox for
	// the Relay to redeliver (local compensation). Redelivery safety is guaranteed
	// by the community-side UNIQUE(user_id, actor_id, type, target_id) dedup.
	outbox *model.NotifyOutboxModel
}

// NewClient builds the delivery client; an empty baseURL returns a no-op (zero
// overhead when community is not deployed). A non-nil outbox enables local
// compensation: the notification is enqueued first, then a synchronous first
// delivery is attempted; on failure it stays pending for Relay redelivery
// (cadence and backoff live on the Relay side; the queue head is immediately
// scannable).
func NewClient(baseURL, token string, timeoutMs int64, outbox *model.NotifyOutboxModel) Client {
	if baseURL == "" {
		return noop{}
	}
	return &client{
		url:    baseURL + "/internal/notifications",
		token:  token,
		client: &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)},
		outbox: outbox,
	}
}

// Publish delivers synchronously (timeout-level): the notification first lands
// in the outbox (idempotent; a write failure is only logged and a direct
// delivery is still attempted), then the synchronous first delivery happens;
// success marks it delivered (Relay no longer redelivers), failure leaves it
// pending for Relay redelivery. The synchronous step exists so the trigger
// path is verifiable; the timeout bound guarantees the main operation is not
// slowed down.
func (c *client) Publish(n Notification) {
	body, err := json.Marshal(n)
	if err != nil {
		logx.Errorf("notify %s: marshal: %v", n.Type, err)
		return
	}
	key := notifyKey(n.Type)
	if c.outbox != nil {
		if err := c.outbox.Enqueue(key, n.Type, string(body), nowUTC()); err != nil {
			logx.Errorf("notify %s: enqueue outbox: %v", n.Type, err)
		}
	}
	if err := c.post(body); err != nil {
		logx.Errorf("notify %s: %v", n.Type, err)
		return
	}
	if c.outbox != nil {
		if err := c.outbox.MarkDelivered(key, nowUTC()); err != nil {
			logx.Errorf("notify %s: mark delivered: %v", n.Type, err)
		}
	}
}

// post is the low-level delivery (2xx counts as accepted; the community side dedups by (user,actor,type,target)).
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
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("community returned %d", resp.StatusCode)
	}
	return nil
}

// notifyKey generates the unique outbox row key (random fact ID, same as
// game-catalog notifications: notifications can be triggered repeatedly and
// each Publish is an independent logical event, so replay relies on the
// community-side dedup rather than a derived key).
func notifyKey(notifyType string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "notify:" + notifyType + ":" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return "notify:" + hex.EncodeToString(buf)
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (c *client) Enabled() bool { return true }

type noop struct{}

func (noop) Publish(Notification) {}
func (noop) Enabled() bool        { return false }
