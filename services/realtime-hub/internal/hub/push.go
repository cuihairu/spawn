package hub

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// Notifier is the offline push outlet (the seam for vendor push bridges): called
// back when zero local deliveries reach the target users; the bridge service
// converts to vendor protocols (APNs/FCM etc.). In multi-instance (Relay) mode,
// zero local deliveries does not mean offline — the distributed push decision
// belongs to the deployment layer, so this is not enabled for now.
type Notifier interface {
	NotifyOffline(userIds []int64, frame []byte)
}

// PushEnvelope is the webhook request body: frame embeds the raw push frame
// (type + payload); the bridge service picks the vendor protocol and rate-limit
// policy.
type PushEnvelope struct {
	UserIds []int64         `json:"user_ids"`
	Frame   json.RawMessage `json:"frame"`
}

// WebhookNotifier is the generic webhook implementation: fire-and-forget POST,
// failures only logged, never affects the main delivery path.
type WebhookNotifier struct {
	url    string
	token  string
	client *http.Client
}

// NewWebhookNotifier omits the X-Push-Token header when token is empty.
func NewWebhookNotifier(url, token string) *WebhookNotifier {
	return &WebhookNotifier{url: url, token: token, client: &http.Client{Timeout: 3 * time.Second}}
}

// NotifyOffline issues a single async POST (batched user_ids merged into one request).
func (n *WebhookNotifier) NotifyOffline(userIds []int64, frame []byte) {
	body, err := json.Marshal(PushEnvelope{UserIds: userIds, Frame: frame})
	if err != nil {
		log.Printf("push: marshal envelope: %v", err)
		return
	}
	go func() {
		req, err := http.NewRequest(http.MethodPost, n.url, bytes.NewReader(body))
		if err != nil {
			log.Printf("push: new request: %v", err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if n.token != "" {
			req.Header.Set("X-Push-Token", n.token)
		}
		resp, err := n.client.Do(req)
		if err != nil {
			log.Printf("push: webhook %s: %v", n.url, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= http.StatusMultipleChoices {
			log.Printf("push: webhook status %d", resp.StatusCode)
		}
	}()
}
