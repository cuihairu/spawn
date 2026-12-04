// Package handler exposes the four realtime-hub endpoints: /health liveness probe,
// /ws client handshake (enters the registry after JWT validation, supports
// watch/unwatch/query control messages), /internal/publish service-to-service
// delivery, /internal/presence service-to-service presence query (all
// authenticated via X-Internal-Token; always 403 when unconfigured).
package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gorilla/websocket"

	"github.com/tappi/tappi/services/realtime-hub/internal/auth"
	"github.com/tappi/tappi/services/realtime-hub/internal/hub"
)

// publishReq is the service-to-service delivery request body.
type publishReq struct {
	UserIds []int64      `json:"user_ids"`
	Event   publishEvent `json:"event"`
}

type publishEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// publishResp is the delivery result (delivered = connections actually enqueued).
type publishResp struct {
	Delivered int `json:"delivered"`
}

// presenceResp is the presence query result (same order as the input, duplicate ids deduplicated).
type presenceResp struct {
	Presence []hub.PresenceStatus `json:"presence"`
}

// Server holds the route wiring.
type Server struct {
	hub           *hub.Hub
	verifier      *auth.Verifier
	internalToken string
	upgrader      websocket.Upgrader
}

func NewServer(h *hub.Hub, v *auth.Verifier, internalToken string) http.Handler {
	s := &Server{
		hub:           h,
		verifier:      v,
		internalToken: internalToken,
		upgrader: websocket.Upgrader{
			ReadBufferSize: 1024, WriteBufferSize: 1024,
			// The JWT query param is the only admission gate: tokens are not sent
			// automatically cross-origin, and Origin checks are meaningless for
			// non-browser clients while only hurting browsers (web :4173 connecting
			// cross-origin through the hub/gateway tunnel), so it is relaxed for
			// the local deployment setup.
			CheckOrigin: func(*http.Request) bool { return true },
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /ws", s.ws)
	mux.HandleFunc("POST /internal/publish", s.publish)
	mux.HandleFunc("GET /internal/presence", s.presence)
	return mux
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ws: browsers cannot send custom headers over WS, so the handshake token goes
// in the query (local deployment setup). Validation failures reject before
// upgrade (plain HTTP 401), leaving no half-open connection.
func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	claims, err := s.verifier.ParseToken(r.URL.Query().Get("token"))
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
		return
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already wrote the error response
	}
	s.hub.Join(claims.UserId, conn)
}

// publish delivers service-to-service: always 403 when the internal token is
// unconfigured (deny by default); delivery is fire-and-forget — enqueue failures
// only count, no error returned.
func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	if s.internalToken == "" || r.Header.Get("X-Internal-Token") != s.internalToken {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}

	var req publishReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if len(req.UserIds) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user_ids required"})
		return
	}
	if req.Event.Type == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "event type required"})
		return
	}

	frame, err := json.Marshal(hub.Frame{Type: req.Event.Type, Data: req.Event.Payload})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "marshal frame"})
		return
	}

	writeJSON(w, http.StatusOK, publishResp{Delivered: s.hub.SendToUsers(req.UserIds, frame)})
}

// presence queries presence service-to-service: user_ids is comma-separated (at
// most 200, truncated beyond that); always 403 when the internal token is
// unconfigured (fail closed, same as publish).
func (s *Server) presence(w http.ResponseWriter, r *http.Request) {
	if s.internalToken == "" || r.Header.Get("X-Internal-Token") != s.internalToken {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}

	raw := r.URL.Query().Get("user_ids")
	if raw == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user_ids required"})
		return
	}
	parts := strings.Split(raw, ",")
	ids := make([]int64, 0, len(parts))
	for _, p := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid user_ids"})
			return
		}
		ids = append(ids, id)
	}

	writeJSON(w, http.StatusOK, presenceResp{Presence: s.hub.Presence(ids)})
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
