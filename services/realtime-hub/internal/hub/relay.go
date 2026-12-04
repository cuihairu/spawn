package hub

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
)

// Relay is the cross-instance delivery outlet: after local delivery, frames
// broadcast through it to the other instances (nil = single-instance in-memory
// mode, the current behavior). Implementations must filter the publisher's own
// loop-back (already delivered locally).
type Relay interface {
	Broadcast(userIds []int64, frame []byte)
	Close() error
}

// RedisChannel is the subscription channel name (shared by all instances).
const RedisChannel = "realtime-hub:events"

// redisEnvelope is the channel payload: frame embeds the raw push frame.
type redisEnvelope struct {
	From    string  `json:"from"`
	UserIds []int64 `json:"user_ids"`
	Frame   []byte  `json:"frame"`
}

// RedisRelay is the Redis pub/sub implementation. Publish timeouts and
// subscription drops are only logged — cross-instance delivery is best-effort,
// local delivery is unaffected.
type RedisRelay struct {
	nodeID  string
	channel string
	rdb     *redis.Client
	pubsub  *redis.PubSub
	stop    chan struct{}
}

// NewRedisRelay connects and subscribes; a ping failure returns an error
// immediately (bad addresses surface at startup — no silent half-available
// instance).
func NewRedisRelay(addr, password, channel string, deliver func(userIds []int64, frame []byte)) (*RedisRelay, error) {
	if channel == "" {
		return nil, fmt.Errorf("relay channel required")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, Password: password})
	pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Ping(pingCtx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis ping %s: %w", addr, err)
	}
	hostname, _ := os.Hostname()
	var randBuf [4]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("generate node id: %w", err)
	}
	r := &RedisRelay{
		nodeID:  fmt.Sprintf("%s-%d-%x", hostname, os.Getpid(), randBuf[:]),
		channel: channel,
		rdb:     rdb,
		pubsub:  rdb.Subscribe(context.Background(), channel),
		stop:    make(chan struct{}),
	}
	// go-redis v9 establishes subscriptions lazily: wait for the subscription
	// confirmation so messages published after this function returns are not missed.
	if _, err := r.pubsub.Receive(pingCtx); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("redis subscribe %s: %w", channel, err)
	}
	go r.readLoop(deliver)
	return r, nil
}

// readLoop consumes channel messages: filters this instance's loop-back and
// hands off to the local deliverer.
func (r *RedisRelay) readLoop(deliver func(userIds []int64, frame []byte)) {
	msgs := r.pubsub.Channel(redis.WithChannelSize(256))
	for {
		select {
		case <-r.stop:
			return
		case msg, ok := <-msgs:
			if !ok {
				return
			}
			var env redisEnvelope
			if err := json.Unmarshal([]byte(msg.Payload), &env); err != nil {
				log.Printf("relay: bad envelope: %v", err)
				continue
			}
			if env.From == r.nodeID {
				continue
			}
			deliver(env.UserIds, env.Frame)
		}
	}
}

// Broadcast publishes a frame to the channel (fire-and-forget, failures only logged).
func (r *RedisRelay) Broadcast(userIds []int64, frame []byte) {
	payload, err := json.Marshal(redisEnvelope{From: r.nodeID, UserIds: userIds, Frame: frame})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := r.rdb.Publish(ctx, r.channel, payload).Err(); err != nil {
		log.Printf("relay: publish: %v", err)
	}
}

// Close stops reading and releases the connection.
func (r *RedisRelay) Close() error {
	close(r.stop)
	return r.rdb.Close()
}
