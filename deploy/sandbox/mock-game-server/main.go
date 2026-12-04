// Command mock-game-server is the reference game server implementation for
// Spawn's delivery seam (GP-203): sandbox walkthroughs previously used a
// throwaway stub ("host-side python3, a few dozen lines, POST always returns
// 200" per the README) with no signature verification and no idempotency -
// just one 200 shy of the production contract. This implementation pins the
// contract down as a runnable reference: a real game server team can
// integrate by checking against this file item by item.
//
// Contract (the outbound side of payments
// services/payments/internal/delivery/dispatcher.go):
//   - POST {endpoint} (the per-game URL + secret configured in payments
//     PUT /admin/games/:gameId/delivery), Content-Type: application/json;
//   - X-Game-Delivery-Signature = hex(HMAC-SHA256(secret, rawBody));
//     **verify the signature before parsing** (same discipline as payment.md
//     security boundary 2);
//   - body: {"orderId","accountId","serverId","roleId","productId","skuId",
//     "form","amountCents","currency"};
//   - 2xx = delivery success (the ledger moves to delivered); non-2xx /
//     unreachable = failure, and payments retries with exponential backoff -
//     hence this service treats duplicate callbacks as **idempotent by
//     orderId** (mutual safety net: an idempotent replay returns 200 without
//     re-granting, never a 500 that would trigger pointless re-delivery).
//
// Environment variables:
//
//	MOCK_GAME_ADDR    listen address (default :9020)
//	MOCK_GAME_SECRET  delivery signature verification secret (same value as
//	                  configured on the payments delivery side; **empty =
//	                  fail-closed, always 403**, loud warning at startup)
//
// Extra surface (sandbox walkthrough only, not part of the contract):
// GET /granted returns the list of granted orders.
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"sync"
)

const maxBodyBytes = 1 << 20

// granted is the idempotency ledger: order IDs already granted (a production
// game server should persist this instead of holding it in memory).
var granted struct {
	mu     sync.Mutex
	orders map[string]bool
}

func init() {
	granted.orders = make(map[string]bool)
}

func secret() string {
	return os.Getenv("MOCK_GAME_SECRET")
}

// verifySignature verifies before parsing: missing header / non-hex /
// mismatch all return false.
func verifySignature(raw []byte, sig string, key string) bool {
	if sig == "" || key == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(raw)
	want, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	return hmac.Equal(want, mac.Sum(nil))
}

func handleDeliver(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Verify the signature before parsing (contract red line): failures always
	// 403, never reading the body back.
	key := secret()
	if key == "" {
		log.Println("deliver rejected: MOCK_GAME_SECRET not configured (fail-closed)")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !verifySignature(raw, r.Header.Get("X-Game-Delivery-Signature"), key) {
		log.Printf("deliver rejected: bad signature (order payload %d bytes)", len(raw))
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var body struct {
		OrderId   string `json:"orderId"`
		AccountId string `json:"accountId"`
		ServerId  int64  `json:"serverId"`
		RoleId    string `json:"roleId"`
		SkuId     string `json:"skuId"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.OrderId == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	granted.mu.Lock()
	duplicate := granted.orders[body.OrderId]
	granted.orders[body.OrderId] = true
	granted.mu.Unlock()
	if duplicate {
		// Idempotent replay: already granted, do not grant again, still 200
		// (avoids triggering a pointless payments re-delivery).
		log.Printf("order %s replay: already granted, idempotent 200", body.OrderId)
	} else {
		log.Printf("order %s granted (account=%s server=%d role=%s sku=%s)",
			body.OrderId, body.AccountId, body.ServerId, body.RoleId, body.SkuId)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok": true, "orderId": body.OrderId, "duplicate": duplicate,
	})
}

func handleGranted(w http.ResponseWriter, r *http.Request) {
	granted.mu.Lock()
	defer granted.mu.Unlock()
	ids := make([]string, 0, len(granted.orders))
	for id := range granted.orders {
		ids = append(ids, id)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"count": len(ids), "orderIds": ids})
}

func main() {
	addr := os.Getenv("MOCK_GAME_ADDR")
	if addr == "" {
		addr = ":9020"
	}
	if secret() == "" {
		log.Println("WARN: MOCK_GAME_SECRET empty — every delivery will be rejected 403 (fail-closed). " +
			"Set it to the same value as the secret configured in payments PUT /admin/games/:gameId/delivery.")
	}
	http.HandleFunc("/deliver", handleDeliver)
	http.HandleFunc("/granted", handleGranted)
	log.Printf("mock game server listening on %s (POST /deliver, GET /granted)", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}
