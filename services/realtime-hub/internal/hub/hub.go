// Package hub is the user connection registry and deliverer: userId → multiple
// connections (multi-device simultaneous online), single-node in-memory
// implementation; cross-instance delivery broadcasts best-effort via the optional
// Relay (Redis pub/sub).
package hub

import (
	"encoding/json"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Frame is the push frame format: {"type":"notification","data":{...}}.
type Frame struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Limits on ids per watch/query call and on the per-client watch set (memory bounds).
const (
	maxIDList         = 200
	maxWatchPerClient = 200
	presenceFrameType = "presence"
)

// PresenceStatus is a single-user presence snapshot (shared by query/REST).
type PresenceStatus struct {
	UserId      int64  `json:"user_id"`
	Online      bool   `json:"online"`
	Connections int    `json:"connections"`
	Since       string `json:"since,omitempty"`
}

// presenceEvt is an online/offline transition edge event (pushed to watchers).
type presenceEvt struct {
	UserId int64  `json:"user_id"`
	Online bool   `json:"online"`
	At     string `json:"at"`
}

// Client is one WS connection. send is bounded: full queues drop and count
// (backpressure never blocks publishers).
type Client struct {
	UserId int64

	hub      *Hub
	conn     *websocket.Conn
	send     chan []byte
	watching map[int64]struct{} // set of users this connection watches (guarded by h.mu)
}

// Hub is the connection registry.
type Hub struct {
	queueSize  int
	writeWait  time.Duration
	pingPeriod time.Duration

	mu       sync.RWMutex
	conns    map[int64]map[*Client]struct{}
	since    map[int64]time.Time            // time of the first connection (kept while online)
	watchers map[int64]map[*Client]struct{} // watched user → watching connections
	drops    atomic.Int64                   // overflow drop count (lock-free accumulation across concurrent deliveries)
	relay    Relay                          // cross-instance delivery (nil = single instance)
	notifier Notifier                       // offline push outlet (nil = no push)
}

// SetRelay attaches the cross-instance deliverer (called once at startup, before Serve).
func (h *Hub) SetRelay(r Relay) { h.relay = r }

// SetNotifier attaches the offline push outlet (called once at startup, before Serve).
func (h *Hub) SetNotifier(n Notifier) { h.notifier = n }

// Options holds tunable parameters (zero values fall back to defaults).
type Options struct {
	QueueSize  int
	WriteWait  time.Duration
	PingPeriod time.Duration
}

func (o Options) withDefaults() Options {
	if o.QueueSize <= 0 {
		o.QueueSize = 16
	}
	if o.WriteWait <= 0 {
		o.WriteWait = 10 * time.Second
	}
	if o.PingPeriod <= 0 {
		o.PingPeriod = 30 * time.Second
	}
	return o
}

// New returns an empty registry.
func New(opts Options) *Hub {
	o := opts.withDefaults()
	return &Hub{
		queueSize:  o.QueueSize,
		writeWait:  o.WriteWait,
		pingPeriod: o.PingPeriod,
		conns:      make(map[int64]map[*Client]struct{}),
		since:      make(map[int64]time.Time),
		watchers:   make(map[int64]map[*Client]struct{}),
	}
}

// Register only adds to the registry (no read/write pumps; for tests). On the
// first connection (previously zero) it records since and sends an online event
// to watchers — a second multi-device connection does not trigger it.
func (h *Hub) Register(c *Client) bool {
	c.hub = h
	c.send = make(chan []byte, h.queueSize)
	c.watching = make(map[int64]struct{})
	h.mu.Lock()
	first := false
	set, ok := h.conns[c.UserId]
	if !ok {
		set = make(map[*Client]struct{})
		h.conns[c.UserId] = set
	}
	set[c] = struct{}{}
	if len(set) == 1 {
		h.since[c.UserId] = time.Now()
		first = true
	}
	h.mu.Unlock()
	if first {
		h.notifyPresence(c.UserId, true)
	}
	return first
}

// Join registers and starts the read/write pumps (production path); the online
// event is triggered by Register's transition edge.
func (h *Hub) Join(userId int64, conn *websocket.Conn) *Client {
	c := &Client{UserId: userId, conn: conn}
	h.Register(c)
	go h.readPump(c)
	go h.writePump(c)
	return c
}

// Leave removes from the registry and clears watch relations; idempotent on
// repeat calls. The last disconnect triggers the offline event.
func (h *Hub) Leave(c *Client) {
	h.mu.Lock()
	offline := false
	if set, ok := h.conns[c.UserId]; ok {
		if _, in := set[c]; in {
			delete(set, c)
			if len(set) == 0 {
				delete(h.conns, c.UserId)
				delete(h.since, c.UserId)
				offline = true
			}
		}
	}
	// remove all watch relations of this connection
	for id := range c.watching {
		if ws := h.watchers[id]; ws != nil {
			delete(ws, c)
			if len(ws) == 0 {
				delete(h.watchers, id)
			}
		}
	}
	c.watching = nil
	h.mu.Unlock()

	if offline {
		h.notifyPresence(c.UserId, false)
	}
}

// Watch registers interest in the online/offline status of several users;
// silently truncated past the limit, duplicate watches are idempotent.
func (h *Hub) Watch(c *Client, userIds []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range userIds {
		if _, dup := c.watching[id]; dup {
			continue
		}
		if len(c.watching) >= maxWatchPerClient {
			return
		}
		c.watching[id] = struct{}{}
		set, ok := h.watchers[id]
		if !ok {
			set = make(map[*Client]struct{})
			h.watchers[id] = set
		}
		set[c] = struct{}{}
	}
}

// Unwatch removes interest; ids never watched are silently skipped.
func (h *Hub) Unwatch(c *Client, userIds []int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range userIds {
		if _, ok := c.watching[id]; !ok {
			continue
		}
		delete(c.watching, id)
		if ws := h.watchers[id]; ws != nil {
			delete(ws, c)
			if len(ws) == 0 {
				delete(h.watchers, id)
			}
		}
	}
}

// Presence returns a presence snapshot (at most maxIDList entries, duplicate ids
// deduplicated, input order preserved).
func (h *Hub) Presence(userIds []int64) []PresenceStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if len(userIds) > maxIDList {
		userIds = userIds[:maxIDList]
	}
	out := make([]PresenceStatus, 0, len(userIds))
	seen := make(map[int64]struct{}, len(userIds))
	for _, id := range userIds {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		st := PresenceStatus{UserId: id, Connections: len(h.conns[id]), Online: len(h.conns[id]) > 0}
		if t, ok := h.since[id]; ok {
			st.Since = t.UTC().Format(time.RFC3339)
		}
		out = append(out, st)
	}
	return out
}

// Connections returns a user's current online connection count (observability).
func (h *Hub) Connections(userId int64) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns[userId])
}

// Drops returns the cumulative count of overflow-dropped frames (observability).
func (h *Hub) Drops() int64 {
	return h.drops.Load()
}

// SendToUsers delivers a frame to all online connections of the given users and
// returns the number actually enqueued; full queues drop and count, never
// blocking. With a Relay attached, it broadcasts to other instances after local
// delivery (this instance's loop-back is filtered by the Relay, no duplicate
// delivery); in single-instance mode, users with zero deliveries go to the
// offline push outlet (in multi-instance mode zero local deliveries does not
// mean offline, so no push).
func (h *Hub) SendToUsers(userIds []int64, data []byte) int {
	delivered, missed := h.deliverLocal(userIds, data)
	if h.relay != nil {
		h.relay.Broadcast(userIds, data)
	} else if h.notifier != nil && len(missed) > 0 {
		h.notifier.NotifyOffline(missed, data)
	}
	return delivered
}

// DeliverLocal delivers to this instance (Relay loop-back callback); safe to
// call outside the lock.
func (h *Hub) DeliverLocal(userIds []int64, data []byte) { h.deliverLocal(userIds, data) }

// deliverLocal delivers to this instance's connections (minimal lock holding,
// network calls always outside the lock); returns the delivery count and the
// users with zero local deliveries (input deduplicated).
func (h *Hub) deliverLocal(userIds []int64, data []byte) (int, []int64) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	delivered := 0
	counts := make(map[int64]int, len(userIds))
	order := make([]int64, 0, len(userIds))
	for _, id := range userIds {
		if _, dup := counts[id]; dup {
			continue // duplicate ids delivered only once
		}
		order = append(order, id)
		counts[id] = 0
		for c := range h.conns[id] {
			select {
			case c.send <- data:
				delivered++
				counts[id]++
			default:
				h.drops.Add(1)
				log.Printf("send queue full, drop frame for user %d (total drops %d)", id, h.drops.Load())
			}
		}
	}
	missed := make([]int64, 0, len(order))
	for _, id := range order {
		if counts[id] == 0 {
			missed = append(missed, id)
		}
	}
	return delivered, missed
}

// notifyPresence emits an online/offline transition edge event: snapshots the
// watchers then delivers outside the lock (non-blocking).
func (h *Hub) notifyPresence(userId int64, online bool) {
	h.mu.RLock()
	watchers := make([]*Client, 0, len(h.watchers[userId]))
	for c := range h.watchers[userId] {
		watchers = append(watchers, c)
	}
	h.mu.RUnlock()
	if len(watchers) == 0 {
		return
	}
	evt, err := json.Marshal(presenceEvt{UserId: userId, Online: online, At: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return
	}
	frame, err := json.Marshal(Frame{Type: presenceFrameType, Data: evt})
	if err != nil {
		return
	}
	h.sendToClients(watchers, frame)
}

// sendToClients delivers to the given connections non-blockingly; full queues
// drop and count.
func (h *Hub) sendToClients(clients []*Client, data []byte) {
	for _, c := range clients {
		select {
		case c.send <- data:
		default:
			h.drops.Add(1)
			log.Printf("send queue full, drop frame (total drops %d)", h.drops.Load())
		}
	}
}

// clientMsg is a client upstream control message (watch/unwatch/query/signal).
type clientMsg struct {
	Action  string          `json:"action"`
	UserIds []int64         `json:"user_ids"`
	To      int64           `json:"to"`   // signal: target user
	Room    string          `json:"room"` // signal: client-side negotiation correlation id (passed through)
	Data    json.RawMessage `json:"data"` // signal: signaling body (passed through)
}

// readPump consumes client upstream: the four control message kinds
// watch/unwatch/query/signal; everything else is silently ignored (malformed
// JSON likewise, the connection stays open); the read deadline is refreshed by
// pongs.
func (h *Hub) readPump(c *Client) {
	defer h.Leave(c)
	c.conn.SetReadLimit(4096)
	_ = c.conn.SetReadDeadline(time.Now().Add(2 * h.pingPeriod))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(2 * h.pingPeriod))
	})
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		h.handleClientMsg(c, data)
	}
}

// handleClientMsg routes client control messages; unknown actions and malformed
// JSON are silently ignored.
func (h *Hub) handleClientMsg(c *Client, data []byte) {
	var msg clientMsg
	if err := json.Unmarshal(data, &msg); err != nil {
		return
	}
	switch msg.Action {
	case "watch":
		h.Watch(c, msg.UserIds)
	case "unwatch":
		h.Unwatch(c, msg.UserIds)
	case "query":
		h.replyPresence(c, msg.UserIds)
	case "signal":
		h.relaySignal(c, msg)
	}
}

// replyPresence replies to the requesting connection only with a presence
// snapshot frame (clients have no internal token; pulling goes through the
// existing JWT-authenticated WS channel).
func (h *Hub) replyPresence(c *Client, userIds []int64) {
	items := h.Presence(userIds)
	data, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return
	}
	frame, err := json.Marshal(Frame{Type: presenceFrameType, Data: data})
	if err != nil {
		return
	}
	h.sendToClients([]*Client{c}, frame)
}

// writePump dequeues and writes frames plus periodic pings; a write failure
// disconnects and removes the client.
func (h *Hub) writePump(c *Client) {
	ticker := time.NewTicker(h.pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case data, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(h.writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(h.writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
