// Package notify implements the GP-306 activity message trigger client: on
// activity publish it fans out notifications to the game's reserved audience.
// The audience comes from game-catalog /internal/games/:id/reservation-users
// (the reservation system is owned by the server realm domain); delivery goes
// through community /internal/notifications (in-app messages plus realtime-hub
// remote push live on the community side). An empty URL disables the
// corresponding capability: environments without the dependency services pay
// zero overhead and see zero behavior difference.
//
// Local compensation (outbox): enqueue first, then attempt a synchronous first
// delivery; failures stay pending for Relay redelivery (same as game-catalog,
// where redelivery safety is guaranteed by community-side
// UNIQUE(user,actor,type,target) deduplication).
package notify

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/promotions/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Notification is a single business notification request (fan-out is done on the community side).
type Notification struct {
	UserIds   []int64 `json:"user_ids"`
	Type      string  `json:"type"`
	TargetId  int64   `json:"target_id"`
	Content   string  `json:"content"`
	ActorName string  `json:"actor_name,omitempty"`
}

// Client is the activity notification client; nil-safe (empty URL = capability disabled).
type Client struct {
	communityURL string // community base URL; empty = no delivery
	catalogURL   string // game-catalog base URL; empty = no audience fetch
	token        string
	client       *http.Client
	// non-nil outbox = failed deliveries land in the outbox for Relay redelivery
	// (local compensation). Redelivery safety is guaranteed by community-side
	// UNIQUE(user_id, actor_id, type, target_id) deduplication.
	outbox *model.NotifyOutboxModel
}

func New(communityURL, catalogURL, token string, outbox *model.NotifyOutboxModel) *Client {
	return &Client{
		communityURL: communityURL,
		catalogURL:   catalogURL,
		token:        token,
		client:       &http.Client{Timeout: 3 * time.Second},
		outbox:       outbox,
	}
}

// Enabled reports whether a delivery channel is configured (callers use it to skip the expensive audience query).
func (c *Client) Enabled() bool { return c != nil && c.communityURL != "" }

// Publish delivers a notification (3s timeout; failures are only logged —
// notifications never affect the publish outcome). It enqueues to the outbox
// first (idempotent; write failures are only logged and the direct attempt
// still proceeds), then attempts the synchronous first delivery; success marks
// delivered (the Relay stops redelivering), failure leaves it pending for
// Relay redelivery.
func (c *Client) Publish(n Notification) {
	if !c.Enabled() {
		return
	}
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

// post is the low-level delivery (any 2xx counts as accepted; community deduplicates by (user,actor,type,target)).
func (c *Client) post(body []byte) error {
	req, err := http.NewRequest(http.MethodPost, c.communityURL+"/internal/notifications", bytes.NewReader(body))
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

// notifyKey generates the outbox row unique key (a random fact ID, same as the
// game-catalog notification: notifications can fire repeatedly, each Publish is
// an independent logical event, and replay relies on community-side
// deduplication rather than a derived key).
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

// ReservationUsers fetches the game-scoped deduplicated reservation audience;
// it returns an error when catalog is not configured or the query fails, and
// the caller decides how to degrade (log and skip).
func (c *Client) ReservationUsers(gameID string) ([]int64, error) {
	if c == nil || c.catalogURL == "" {
		return nil, fmt.Errorf("game-catalog not configured")
	}
	req, err := http.NewRequest(http.MethodGet,
		c.catalogURL+"/internal/games/"+gameID+"/reservation-users", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Internal-Token", c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog returned %d", resp.StatusCode)
	}
	var body struct {
		GameId  string  `json:"game_id"`
		UserIds []int64 `json:"user_ids"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.UserIds, nil
}
