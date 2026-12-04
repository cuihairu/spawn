package promotion

// GP-302 activity reward evaluation bridge: after an order is PAID, the order
// facts (including the base purchase quantity fixed from server-side product
// configuration) are pushed to promotions for evaluation of bonus grants. The
// promotion_evaluations queue table persists them with exponential-backoff
// redelivery (same as delivery recovery; scanning resumes after a process
// restart); the promotions side dedups idempotently by (order_id, activity_id),
// making at-least-once safe.
//
// Signature: X-Reward-Signature = hex(HMAC-SHA256(secret, rawBody)), mirroring
// the promotions-side signature verification (verified before parsing,
// fail-closed when no secret is configured).

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/tappi/tappi/services/payments/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Facts is the order fact pushed to promotions (the base quantity comes from
// server-side product configuration, not the client). GP-303 adds first/
// cumulative purchase facts: FirstPurchase = the same account has no earlier
// PAID/DELIVERED order for the same game; CumulativeCents = the cumulative
// net top-up amount (PAID/DELIVERED paid total − EXECUTED refunds).
type Facts struct {
	OrderId         string `json:"order_id"`
	GameId          string `json:"game_id"`
	ServerId        int64  `json:"server_id"`
	RoleId          string `json:"role_id"`
	AccountId       string `json:"account_id"`
	SkuId           string `json:"sku_id"`
	ProductId       string `json:"product_id"`
	Channel         string `json:"channel"`
	PaidCents       int64  `json:"paid_cents"`
	Currency        string `json:"currency"`
	PaidAt          string `json:"paid_at"`
	BaseQuantity    int64  `json:"base_quantity"`
	FirstPurchase   bool   `json:"first_purchase,omitempty"`
	CumulativeCents int64  `json:"cumulative_cents,omitempty"`
}

// Bridge is the evaluation queue dispatch bridge.
type Bridge struct {
	db      *model.PromotionEvalModel
	baseURL string
	secret  string
	hc      *http.Client
}

// NewBridge constructs the bridge; an empty baseURL leaves the decision not to
// start scanning to the caller (the order surface behaves the same when the
// promotions service is not deployed).
func NewBridge(db *model.PromotionEvalModel, baseURL, secret string, timeoutMs int64) *Bridge {
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	return &Bridge{
		db:      db,
		baseURL: baseURL,
		secret:  secret,
		hc:      &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)},
	}
}

// Enabled reports whether the promotions upstream is configured (gates enqueueing and scanning).
func (b *Bridge) Enabled() bool { return b != nil && b.baseURL != "" }

// Enqueue enqueues order facts (idempotent; channel is the channel identifier for callback routing).
func (b *Bridge) Enqueue(orderID, channel string, facts Facts) error {
	payload, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	return b.db.Enqueue(orderID, channel, string(payload))
}

// DeliverOnce pushes a single queue row; success marks done, failure backs off
// exponentially (capped at 6x).
func (b *Bridge) DeliverOnce(ctx context.Context, row *model.PromotionEval) error {
	attempts := row.Attempts + 1
	if err := b.post(ctx, []byte(row.Payload)); err != nil {
		mult := attempts
		if mult > 6 {
			mult = 6
		}
		next := time.Now().UTC().Add(time.Minute * time.Duration(mult)).Format(time.RFC3339Nano)
		if err2 := b.db.MarkFailed(row.OrderId, attempts, truncate(err.Error(), 500), next); err2 != nil {
			return fmt.Errorf("failed to record evaluation failure: %v (cause: %w)", err2, err)
		}
		return err
	}
	return b.db.MarkDone(row.OrderId)
}

// post is the signed push (2xx counts as accepted; promotions accepting does
// not mean granted — ledger facts follow its response, and its internal
// processing is idempotent).
func (b *Bridge) post(ctx context.Context, payload []byte) error {
	mac := hmac.New(sha256.New, []byte(b.secret))
	mac.Write(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		b.baseURL+"/internal/reward-evaluations", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Reward-Signature", hex.EncodeToString(mac.Sum(nil)))
	resp, err := b.hc.Do(req)
	if err != nil {
		return fmt.Errorf("promotions unreachable: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("promotions evaluation endpoint returned %d", resp.StatusCode)
	}
	return nil
}

// Scan is the scanning loop (same as delivery recovery): due pending/failed
// rows are redelivered; exits when ctx is cancelled.
func (b *Bridge) Scan(ctx context.Context, interval time.Duration) {
	if !b.Enabled() {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rows, err := b.db.ListRetry(time.Now().UTC().Format(time.RFC3339), 100)
			if err != nil {
				logx.Errorf("promotion eval scan failed: %v", err)
				continue
			}
			for _, row := range rows {
				if err := b.DeliverOnce(ctx, row); err != nil {
					logx.Errorf("promotion eval order=%s failed: %v", row.OrderId, err)
				}
			}
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
