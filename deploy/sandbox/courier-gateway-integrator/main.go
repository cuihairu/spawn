// Command courier-gateway-integrator is the Courier payments/identity
// integration gateway for the Spawn sandbox (GP-005 joint sandbox / GP-203
// deployment-side assembly, decided 2026-11-23).
//
// Background: courier's frozen gateway binary (gateway/cmd/gateway) registers
// no SKUs at startup (teller.AddSku is an assembly-time Go method only, with
// no HTTP admin endpoint) and wires no delivery hook (teller.Options.Deliver
// nil = sandbox bare-run where bookkeeping alone means delivery success), so
// the whole chain stalls on an empty price table (ordering fails with 404
// PAYMENT_SKU_NOT_FOUND, observed live on 2026-11-23). The legitimate path
// noted by GP-203: "the integrating party builds a binary embedding teller".
//
// This assembly only composes courier's exported packages (providers/account +
// providers/teller + auth/middleware/routing); it does not modify the courier
// repo or copy its main.go:
//   - at startup it registers the price table via COURIER_TELLER_SKUS
//     (aligned with spawn payments payment_products id/amount/currency,
//     otherwise ordering amount drifts into a 409);
//   - the Deliver hook forwards to spawn payments POST /internal/deliveries
//     (instruction shape aligned with delivery.Instruction;
//     X-Delivery-Signature = HMAC-SHA256 hex, secret same as payments
//     PAYMENTS_DELIVERY_SECRET);
//   - identity/payments are the chain carriers; support (croupier) is mounted
//     since 2026-12-04 so support tickets are actually creatable in the joint
//     sandbox (GP-307 walkthrough gap: with the domain unmounted every ticket
//     call degraded to 501 COMMON_CAPABILITY_DISABLED; the agent-side
//     reply/close stays in-process per the frozen contract, no HTTP admin
//     plane is invented here); the remaining capability domains stay
//     unconfigured and degrade to 501 COMMON_CAPABILITY_DISABLED (routing
//     semantics).
//
// The production management plane (SKU HTTP admin / refunds / resends /
// lookups) still goes through the Courier proposal
// (docs/zh/architecture/courier-payments-management-proposal.md); this
// assembly does not replace the proposal, it only unblocks sandbox/deployment
// wiring.
//
// Environment variables:
//
//	COURIER_GATEWAY_ADDR              listen address (default :8080)
//	COURIER_OAUTH_DISABLED            =1 disables the oauth domain (501)
//	COURIER_PAYMENTS_CHANNEL_SECRET   channel callback HMAC (empty = fail-closed 403)
//	COURIER_PAYMENTS_STATE            order state snapshot path (default in-memory only)
//	COURIER_TELLER_SKUS               price table JSON:
//	                                  [{"id","productId","form","amountCents","currency"}]
//	COURIER_PAYMENTS_DELIVER_WEBHOOK  delivery webhook URL (e.g.
//	                                  http://payments:8898/internal/deliveries; empty = not wired)
//	COURIER_PAYMENTS_DELIVER_SECRET   delivery webhook HMAC (same as payments
//	                                  PAYMENTS_DELIVERY_SECRET; webhook set but secret empty = not wired)
//	COURIER_PAYMENTS_ADMIN_TOKEN      management-plane S2S credential (Bearer;
//	                                  v1.2 admin endpoints /v1/payments/admin/*;
//	                                  same value as the spawn payments container's
//	                                  COURIER_PAYMENTS_ADMIN_TOKEN; empty = fail-closed,
//	                                  admin endpoints always 401)
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cuihairu/courier/gateway/auth"
	"github.com/cuihairu/courier/gateway/middleware"
	"github.com/cuihairu/courier/gateway/providers"
	"github.com/cuihairu/courier/gateway/providers/account"
	"github.com/cuihairu/courier/gateway/providers/croupier"
	"github.com/cuihairu/courier/gateway/providers/teller"
	"github.com/cuihairu/courier/gateway/routing"
	"github.com/cuihairu/courier/gateway/scope"
)

// deliveryPayload matches the camelCase JSON shape of spawn payments
// delivery.Instruction (teller.Delivery has no json tags, so marshaling it
// directly would yield Go field names).
type deliveryPayload struct {
	OrderId     string `json:"orderId"`
	AccountId   string `json:"accountId"`
	SkuId       string `json:"skuId"`
	ProductId   string `json:"productId"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
}

// skuSpec is a single price table entry of COURIER_TELLER_SKUS.
type skuSpec struct {
	ID          string `json:"id"`
	ProductId   string `json:"productId"`
	Form        string `json:"form"`
	AmountCents int64  `json:"amountCents"`
	Currency    string `json:"currency"`
}

func main() {
	addr := os.Getenv("COURIER_GATEWAY_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	skus, err := skusFromEnv()
	if err != nil {
		log.Fatalf("courier-gateway-integrator: COURIER_TELLER_SKUS invalid: %v", err)
	}
	handler, err := assemble(skus)
	if err != nil {
		log.Fatalf("courier-gateway-integrator: assemble failed: %v", err)
	}

	log.Printf("courier-gateway-integrator listening on %s", addr)
	log.Fatal(newServer(addr, handler).ListenAndServe())
}

// assemble builds the handler (the account+teller domains). Extracted for
// testing: the assembly reads environment variables to inject SKUs/Deliver;
// everything else composes courier's exported packages.
func assemble(skus []skuSpec) (http.Handler, error) {
	// The sandbox maps to env=sandbox (the convention seed-example-game.sh uses
	// when writing courier_game_mapping); the gateway's scope env registry
	// defaults to dev/staging/prod only - the contract is registry-based
	// (extensible per scope.md), so we register explicitly at assembly time
	// rather than silently falling back to dev.
	scope.RegisterEnv("sandbox")

	reg := providers.NewRegistry()

	// Identity domain: account (the frozen /v1/identity/* contract carrier for
	// delegated login/sessions/deletion).
	acc := account.New(account.Options{
		DeleteGrace:   account.DefaultDeleteGrace,
		OAuthDisabled: os.Getenv("COURIER_OAUTH_DISABLED") == "1",
	})
	reqAuth := auth.RequireAuth(acc.Verifier())

	// Payments domain: teller (SKU price table + order state machine + callback
	// signature verification + Deliver + management-plane credential
	// (v1.2 refunds/resends/lookups; GP-204 deployment activation).
	tellerP := teller.New(teller.Options{
		RequireAuth:   reqAuth,
		ChannelSecret: os.Getenv("COURIER_PAYMENTS_CHANNEL_SECRET"),
		StateFile:     os.Getenv("COURIER_PAYMENTS_STATE"),
		Deliver:       deliverHook(),
		AdminToken:    os.Getenv("COURIER_PAYMENTS_ADMIN_TOKEN"),
	})
	for _, s := range skus {
		tellerP.AddSku(s.ID, s.ProductId, s.Form, s.AmountCents, s.Currency)
		log.Printf("courier-gateway-integrator: sku %s registered (%d %s)",
			s.ID, s.AmountCents, s.Currency)
	}

	for _, h := range []providers.Handler{acc, tellerP} {
		if err := reg.Register(h); err != nil {
			return nil, fmt.Errorf("register %s: %w", h.Name(), err)
		}
	}

	// Support domain: croupier (the sandbox walkthrough needs actually creatable
	// tickets, GP-307; in-memory tickets/FAQ, auth via the same account
	// verifier; agent-side reply/close stays in-process per the frozen
	// contract - no HTTP admin plane is mounted here).
	supportP := croupier.New(croupier.Options{
		RequireAuth: reqAuth,
	})
	if err := reg.Register(supportP); err != nil {
		return nil, fmt.Errorf("register %s: %w", supportP.Name(), err)
	}

	// Mount the identity/payments/support domains; the remaining capability
	// domains stay unconfigured = degraded 501.
	defaults := providers.Config{
		providers.CapIdentity: {Primary: account.DefaultName},
		providers.CapPayments: {Primary: teller.DefaultName},
		providers.CapSupport:  {Primary: croupier.DefaultName},
	}
	chain := middleware.Chain(middleware.NewRateLimiter(120, 60))
	return middleware.MaxBody(middleware.MaxBodyBytes)(
		middleware.Maintenance(noMaintenance)(routing.New(reg, defaults, chain))), nil
}

// deliverHook builds the teller Deliver hook: it is wired only when both the
// webhook and the secret are present (a partial config never silently
// degrades into a sandbox bare-run - to bare-run, deliberately leave the
// webhook unset, and the log spells that out).
// Unexpected status codes / network errors return err, and teller leaves the
// order PAID pending reconciliation per its contract.
func deliverHook() func(teller.Delivery) error {
	webhook := strings.TrimSpace(os.Getenv("COURIER_PAYMENTS_DELIVER_WEBHOOK"))
	secret := os.Getenv("COURIER_PAYMENTS_DELIVER_SECRET")
	if webhook == "" {
		log.Printf("courier-gateway-integrator: COURIER_PAYMENTS_DELIVER_WEBHOOK empty, Deliver not wired (nil = sandbox success)")
		return nil
	}
	if secret == "" {
		log.Printf("courier-gateway-integrator: COURIER_PAYMENTS_DELIVER_WEBHOOK set but secret empty, Deliver not wired (nil = sandbox success)")
		return nil
	}
	client := &http.Client{Timeout: 30 * time.Second}
	return func(d teller.Delivery) error {
		body, err := json.Marshal(deliveryPayload{
			OrderId:     d.OrderID,
			AccountId:   d.AccountID,
			SkuId:       d.SkuID,
			ProductId:   d.ProductID,
			Form:        d.Form,
			AmountCents: d.AmountCents,
			Currency:    d.Currency,
		})
		if err != nil {
			return fmt.Errorf("marshal delivery: %w", err)
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req, err := http.NewRequest(http.MethodPost, webhook, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build delivery request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Delivery-Signature", hex.EncodeToString(mac.Sum(nil)))
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("post delivery webhook: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("delivery webhook %s: status %d", webhook, resp.StatusCode)
		}
		return nil
	}
}

// skusFromEnv parses COURIER_TELLER_SKUS (a JSON array). Syntax errors are
// configuration errors and return an error (the caller refuses to start -
// fail-fast, no silent empty table).
func skusFromEnv() ([]skuSpec, error) {
	raw := strings.TrimSpace(os.Getenv("COURIER_TELLER_SKUS"))
	if raw == "" {
		return nil, nil
	}
	var out []skuSpec
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// noMaintenance: the minimal assembly mounts no scribe maintenance gate and is
// never under maintenance.
func noMaintenance() bool { return false }

// newServer sets explicit timeouts (same as the courier gateway:
// ReadHeader/Read/Idle; WriteTimeout deliberately 0 because the SSE streaming
// endpoints are long-lived write connections).
func newServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}
