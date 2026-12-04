// Package notify delivers business notifications to community /internal/notifications
// (GP-306: server-open reminders / version notifications). The community side fans
// out, persists, and pushes remotely via realtime-hub.
// An empty Url means no-op: zero overhead and zero behavior difference in
// environments where community is not deployed.
package notify

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Notification is a single business notification request (fan-out happens on
// the community side).
type Notification struct {
	UserIds   []int64 `json:"user_ids"`
	Type      string  `json:"type"`
	TargetId  int64   `json:"target_id"`
	Content   string  `json:"content"`
	ActorName string  `json:"actor_name,omitempty"`
}

// Publisher is the notification delivery port. Implementations return no error
// to the caller: delivery failures are only logged and never affect the main
// operation (same contract as community's persist → WS push).
type Publisher interface {
	Publish(n Notification)
	// Enabled lets callers skip expensive audience queries (e.g. fetching the
	// reservation audience across services).
	Enabled() bool
}

type publisher struct {
	url    string // community base URL; empty = no-op
	token  string
	client *http.Client
	// outbox non-nil = failed deliveries are first persisted to the outbox for
	// the Relay to redeliver (local compensation). Redelivery safety is guaranteed
	// by the community-side UNIQUE(user_id, actor_id, type, target_id) dedup.
	outbox *model.NotifyOutboxModel
}

// NewPublisher builds a publisher; an empty url returns the no-op implementation.
// With outbox non-nil, local compensation is enabled: enqueue first, then the
// initial synchronous delivery; on failure the row stays pending for the Relay
// to redeliver (pacing and backoff live on the Relay side; the queue head is
// scannable immediately).
func NewPublisher(url, token string, outbox *model.NotifyOutboxModel) Publisher {
	if url == "" {
		return noop{}
	}
	return &publisher{
		url:    url + "/internal/notifications",
		token:  token,
		client: &http.Client{Timeout: 3 * time.Second},
		outbox: outbox,
	}
}

// Publish delivers synchronously (3s timeout): enqueue to the outbox first
// (idempotent; enqueue failures are only logged and direct delivery is still
// attempted), then the initial synchronous delivery; success marks delivered
// (the Relay will not redeliver), failure leaves pending for the Relay to
// redeliver. Synchronous delivery keeps the trigger path acceptance-testable
// (tests assert the community side receives the fan-out); the 3s cap guarantees
// the main operation is not slowed down.
func (p *publisher) Publish(n Notification) {
	body, err := json.Marshal(n)
	if err != nil {
		logx.Errorf("notify %s: marshal: %v", n.Type, err)
		return
	}
	key := notifyKey(n.Type)
	if p.outbox != nil {
		if err := p.outbox.Enqueue(key, n.Type, string(body), nowUTC()); err != nil {
			logx.Errorf("notify %s: enqueue outbox: %v", n.Type, err)
		}
	}
	if err := p.post(body); err != nil {
		logx.Errorf("notify %s: %v", n.Type, err)
		return
	}
	if p.outbox != nil {
		if err := p.outbox.MarkDelivered(key, nowUTC()); err != nil {
			logx.Errorf("notify %s: mark delivered: %v", n.Type, err)
		}
	}
}

// post is the low-level delivery (2xx counts as accepted; the community side
// dedups by (user,actor,type,target)).
func (p *publisher) post(body []byte) error {
	req, err := http.NewRequest(http.MethodPost, p.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", p.token)
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("community returned %d", resp.StatusCode)
	}
	return nil
}

// notifyKey generates the unique outbox row key (random fact ID, same approach
// as the download fact: notifications may fire repeatedly and each Publish is an
// independent logical event; replay relies on community-side dedup rather than
// a derived key).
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

func (p *publisher) Enabled() bool { return true }

type noop struct{}

func (noop) Publish(Notification) {}
func (noop) Enabled() bool        { return false }
