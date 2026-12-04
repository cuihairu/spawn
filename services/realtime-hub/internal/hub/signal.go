package hub

import "encoding/json"

// signalFrameType is the signaling downstream frame type: data embeds
// {from, room, data}, where data is a WebRTC offer/answer/ICE candidate etc.
// (the hub neither parses it nor keeps state).
const signalFrameType = "signal"

// signalPayload is the signaling forward body: room is the client-side
// negotiation correlation id (passed through as-is).
type signalPayload struct {
	From int64           `json:"from"`
	Room string          `json:"room,omitempty"`
	Data json.RawMessage `json:"data"`
}

// relaySignal forwards one signaling message to all online connections of the
// target user (excluding the sender's connection, so the sender's own
// multi-device self-signal does not loop back); in Relay mode it also
// broadcasts cross-instance as a fallback (the publisher's loop-back is
// filtered by the Relay). Stateless and best-effort: offline targets are
// silently dropped, retries belong to the client negotiation layer; the size
// cap is the upstream read limit of 4096.
func (h *Hub) relaySignal(c *Client, msg clientMsg) {
	if msg.To <= 0 {
		return
	}
	payload, err := json.Marshal(signalPayload{From: c.UserId, Room: msg.Room, Data: msg.Data})
	if err != nil {
		return
	}
	frame, err := json.Marshal(Frame{Type: signalFrameType, Data: payload})
	if err != nil {
		return
	}
	h.sendToConnsOf(msg.To, c, frame)
	if h.relay != nil {
		h.relay.Broadcast([]int64{msg.To}, frame)
	}
}

// sendToConnsOf delivers non-blockingly to all connections of a user
// (optionally excluding one, e.g. the sender itself).
func (h *Hub) sendToConnsOf(userId int64, exclude *Client, data []byte) {
	h.mu.RLock()
	targets := make([]*Client, 0, len(h.conns[userId]))
	for c := range h.conns[userId] {
		if c != exclude {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	h.sendToClients(targets, data)
}
