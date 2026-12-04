package delivery

// GP-203 delivery seam: the Courier teller Deliver is an in-process Go hook
// (frozen-repo gateway not wired = nil Deliver, sandbox success); production
// wiring (Courier proposal / GP-005 joint sandbox) hits this dispatcher via a
// signed webhook. The instruction shape matches teller.Delivery
// (OrderID/AccountID/SkuID/ProductID/Form/AmountCents/Currency).
//
// Idempotency (payment.md v1.1 security boundary 3): an order_id-unique
// ledger; an already-delivered order returns success directly and is never
// delivered twice; the game server is equally order-idempotent per the
// contract (they back each other up). Failure: the ledger records failed for
// make-up delivery/scheduled recovery redelivery; the order stays PAID in
// teller for reconciliation, and this service does not copy the order state
// machine.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tappi/tappi/services/payments/model"
)

// Instruction delivery instruction (webhook body; field semantics aligned
// with teller.Delivery).
type Instruction struct {
	OrderId     string `json:"orderId"`
	AccountId   string `json:"accountId"`
	SkuId       string `json:"skuId"`
	ProductId   string `json:"productId"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
}

// Game server delivery request header: X-Game-Delivery-Signature =
// hex(HMAC-SHA256(endpointSecret, rawBody)); the game server verifies the
// signature before parsing.
const gameSignatureHeader = "X-Game-Delivery-Signature"

// locksEntry per-order in-process serialization entry: mu serializes
// same-order dispatches; refs counts concurrent holders (guarded by
// Dispatcher.locksMu) and the entry is deleted from the map when refs reach
// zero (P1-2: prevents unbounded sync.Map growth — the original implementation
// stored without deleting, leaving one Mutex per order resident forever).
type locksEntry struct {
	mu   sync.Mutex
	refs int
}

// Dispatcher delivery dispatcher: verify ownership/amount → call the game
// server delivery endpoint → record in the ledger.
type Dispatcher struct {
	db          *model.DeliveryModel
	products    *model.ProductModel
	hc          *http.Client
	backoff     time.Duration
	onDelivered func(orderID string) // delivered callback (order projection DELIVERED; nil safe)
	locks       sync.Map             // order id -> *locksEntry
	locksMu     sync.Mutex           // guards entry lifecycle (create/refs/delete), holds no business lock
}

// NewDispatcher builds the dispatcher; baseBackoff is the base redelivery
// interval after failure (the recovery face backs off exponentially on
// attempts, capped at 6x); onDelivered is the delivered hook (read-only order
// projection, nil safe).
func NewDispatcher(db *model.DeliveryModel, products *model.ProductModel, timeoutMs int64, baseBackoff time.Duration, onDelivered func(orderID string)) *Dispatcher {
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	if baseBackoff <= 0 {
		baseBackoff = time.Minute
	}
	return &Dispatcher{
		db:          db,
		products:    products,
		hc:          &http.Client{Timeout: time.Millisecond * time.Duration(timeoutMs)},
		backoff:     baseBackoff,
		onDelivered: onDelivered,
	}
}

// acquire fetches (or creates) the order serialization entry and increments
// the reference count; the caller pairs mu.Lock with release (mu.Unlock +
// count decrement/delete when due).
func (d *Dispatcher) acquire(orderID string) *locksEntry {
	d.locksMu.Lock()
	defer d.locksMu.Unlock()
	v, ok := d.locks.Load(orderID)
	if !ok {
		e := &locksEntry{}
		d.locks.Store(orderID, e)
		v = e
	}
	e := v.(*locksEntry)
	e.refs++
	return e
}

// release decrements the reference count; at zero the map entry is deleted
// (no concurrent holders, safe to delete).
func (d *Dispatcher) release(orderID string, e *locksEntry) {
	d.locksMu.Lock()
	defer d.locksMu.Unlock()
	e.refs--
	if e.refs == 0 {
		d.locks.Delete(orderID)
	}
}

// Dispatch delivers one delivery instruction. On success returns nil (ledger
// delivered); on failure returns an error (ledger failed, so the caller can
// return non-nil from the teller Deliver hook and leave the order PAID).
func (d *Dispatcher) Dispatch(ctx context.Context, in Instruction) error {
	if strings.TrimSpace(in.OrderId) == "" {
		return errors.New("delivery instruction missing order id")
	}
	entry := d.acquire(in.OrderId)
	entry.mu.Lock()
	defer func() {
		entry.mu.Unlock()
		d.release(in.OrderId, entry)
	}()

	row, err := d.db.Get(in.OrderId)
	if errors.Is(err, model.ErrDeliveryOrderNotFound) {
		// Not placed through this service or the ledger row is missing (e.g.
		// ledger corruption): backfill from the instruction; the recharge
		// target is filled in by make-up delivery later.
		row = &model.DeliveryOrder{
			OrderId: in.OrderId, SkuId: in.SkuId, ProductId: in.ProductId,
			Form: in.Form, AmountCents: in.AmountCents, Currency: in.Currency,
		}
		if createErr := d.db.CreateTarget(row); createErr != nil && !errors.Is(createErr, model.ErrDeliveryOrderExists) {
			return fmt.Errorf("create delivery ledger failed: %w", createErr)
		}
		if row, err = d.db.Get(in.OrderId); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	// Idempotency: an already-delivered order returns success directly, no second delivery.
	if row.Status == model.DeliveryStatusDelivered {
		return nil
	}

	product, err := d.products.Get(in.SkuId)
	if err != nil {
		return d.fail(row, fmt.Errorf("product not found: %s", in.SkuId))
	}
	// Merchant ownership/amount is re-checked on the delivery face (F15):
	// drift between the ledger owner and the product config is rejected.
	if row.GameId != "" && row.GameId != product.GameId {
		return d.fail(row, fmt.Errorf("order game %s does not match product game %s", row.GameId, product.GameId))
	}
	if in.ProductId != product.ProductId || in.AmountCents != product.AmountCents || in.Currency != product.Currency {
		return d.fail(row, fmt.Errorf("delivery instruction does not match product config: sku=%s product=%s/%s amount=%d%s want %s/%d%s",
			in.SkuId, in.ProductId, in.Form, in.AmountCents, in.Currency,
			product.ProductId, product.AmountCents, product.Currency))
	}
	if row.ServerId <= 0 {
		return d.fail(row, errors.New("missing recharge target (server)"))
	}
	ep, err := d.db.GetEndpoint(product.GameId)
	if err != nil || !ep.Enabled || ep.Secret == "" {
		return d.fail(row, fmt.Errorf("game %s has no configured delivery endpoint", product.GameId))
	}

	payload, err := json.Marshal(map[string]any{
		"orderId":     in.OrderId,
		"accountId":   in.AccountId,
		"serverId":    row.ServerId,
		"roleId":      row.RoleId,
		"productId":   product.ProductId,
		"skuId":       in.SkuId,
		"form":        in.Form,
		"amountCents": in.AmountCents,
		"currency":    in.Currency,
	})
	if err != nil {
		return d.fail(row, err)
	}
	mac := hmac.New(sha256.New, []byte(ep.Secret))
	mac.Write(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return d.fail(row, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(gameSignatureHeader, hex.EncodeToString(mac.Sum(nil)))
	resp, err := d.hc.Do(req)
	if err != nil {
		return d.fail(row, fmt.Errorf("game server unreachable: %w", err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return d.fail(row, fmt.Errorf("game server delivery endpoint returned %d: %s", resp.StatusCode, truncate(string(raw), 256)))
	}
	if err := d.db.MarkDelivered(in.OrderId); err != nil {
		return fmt.Errorf("mark delivery delivered failed: %w", err)
	}
	if d.onDelivered != nil {
		d.onDelivered(in.OrderId)
	}
	return nil
}

// fail records the failure and schedules the next redelivery with exponential
// backoff (capped at 6x), returning the cause unchanged.
func (d *Dispatcher) fail(row *model.DeliveryOrder, cause error) error {
	mult := row.Attempts + 1
	if mult > 6 {
		mult = 6
	}
	next := time.Now().UTC().Add(d.backoff * time.Duration(mult)).Format(time.RFC3339Nano)
	if err := d.db.MarkFailed(row.OrderId, truncate(cause.Error(), 500), next); err != nil {
		return fmt.Errorf("mark delivery failed: %v (cause: %w)", err, cause)
	}
	return cause
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
