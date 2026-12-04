// Package ticket game launch tickets: short-lived, single-use, bound to a
// game_id (onboarding design §1.3 step 5). A ticket is destroyed right after it
// is exchanged for a Courier scope-bound token; the Courier token plaintext is
// only held briefly in memory and never persisted (it dies on restart, which is
// acceptable).
package ticket

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/tappi/tappi/services/courier-adapter/courier"
)

var ErrTicketNotFound = errors.New("ticket not found or already redeemed")

// Ticket is a pending launch ticket.
type Ticket struct {
	Token         string
	SpawnUserID   int64
	CourierGameID string
	Env           string
	Session       *courier.Session
	ExpiresAt     time.Time
}

type Store struct {
	mu    sync.Mutex
	ttl   time.Duration
	items map[string]*Ticket
}

func NewStore(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = 120 * time.Second
	}
	return &Store{ttl: ttl, items: make(map[string]*Ticket)}
}

// sweepLocked removes expired tickets (the caller must hold the lock). Lazy
// sweeping: it runs one round alongside each Issue so a ticket that has expired
// but was never Redeemed does not stay in the map forever (P1-1 fix -- the old
// implementation only deleted a single ticket on a Redeem hit, leaking every
// expired-but-never-redeemed ticket). Tickets are short-lived, single-use and
// few, so an O(n) scan is acceptable.
func (s *Store) sweepLocked(now time.Time) {
	for k, t := range s.items {
		if now.After(t.ExpiresAt) {
			delete(s.items, k)
		}
	}
}

// Issue issues a ticket (32B random hex).
func (s *Store) Issue(spawnUserID int64, courierGameID, env string, sess *courier.Session) (*Ticket, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	t := &Ticket{
		Token:         hex.EncodeToString(buf),
		SpawnUserID:   spawnUserID,
		CourierGameID: courierGameID,
		Env:           env,
		Session:       sess,
		ExpiresAt:     time.Now().Add(s.ttl),
	}
	s.mu.Lock()
	s.sweepLocked(time.Now())
	s.items[t.Token] = t
	s.mu.Unlock()
	return t, nil
}

// Redeem is a one-time exchange: a hit deletes it (including expired
// cleanup); a miss, an expired one or an already redeemed one -> ErrTicketNotFound.
func (s *Store) Redeem(token string) (*Ticket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.items[token]
	if !ok {
		return nil, ErrTicketNotFound
	}
	delete(s.items, token)
	if time.Now().After(t.ExpiresAt) {
		return nil, ErrTicketNotFound
	}
	return t, nil
}
