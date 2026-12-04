// Package realtime delivers realtime events to realtime-hub /internal/publish.
// When Url is empty it is a no-op: environments without realtime-hub have zero
// overhead and zero behavior change.
package realtime

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// Publisher is the event delivery interface. Implementations must not block or return
// errors to callers: delivery failures are only logged and never affect the
// main operation (same contract as notification persistence).
type Publisher interface {
	Publish(eventType string, userIds []int64, payload any)
}

type publisher struct {
	url    string // full publish endpoint; empty = no-op
	token  string
	client *http.Client
}

// NewPublisher builds the publisher; returns a no-op implementation when url is empty.
func NewPublisher(url, token string) Publisher {
	if url == "" {
		return noop{}
	}
	return &publisher{
		url:    url + "/internal/publish",
		token:  token,
		client: &http.Client{Timeout: 3 * time.Second},
	}
}

type publishBody struct {
	UserIds []int64    `json:"user_ids"`
	Event   publishEvt `json:"event"`
}

type publishEvt struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

// Publish is fire-and-forget: network delivery runs in a separate goroutine (3s timeout),
// while serialization failure returns synchronously (an invalid event type is a caller bug, surfaced in the log).
func (p *publisher) Publish(eventType string, userIds []int64, payload any) {
	body, err := json.Marshal(publishBody{UserIds: userIds, Event: publishEvt{Type: eventType, Payload: payload}})
	if err != nil {
		logx.Errorf("realtime publish %s: marshal: %v", eventType, err)
		return
	}
	go func() {
		req, err := http.NewRequest(http.MethodPost, p.url, bytes.NewReader(body))
		if err != nil {
			logx.Errorf("realtime publish %s: %v", eventType, err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Internal-Token", p.token)
		resp, err := p.client.Do(req)
		if err != nil {
			logx.Errorf("realtime publish %s: %v", eventType, err)
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			logx.Errorf("realtime publish %s: hub returned %d", eventType, resp.StatusCode)
		}
	}()
}

type noop struct{}

func (noop) Publish(string, []int64, any) {}
