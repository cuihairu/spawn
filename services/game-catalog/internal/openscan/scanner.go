// Package openscan GP-306 scheduled auto-open of game servers when their schedule comes due.
//
// Beyond a partner PATCH setting open manually, servers whose schedule
// (planned_open_at) has come due are set open automatically by this scan, which
// also triggers the audience reservation notification — the schedule is no longer
// display-only. Due-ness is decided by parsing RFC3339 as an **instant** (planned_open_at
// carries a timezone offset; string comparison is unreliable), and setting open uses a
// conditional UPDATE (it only takes effect if the status is still closed and the schedule
// is unchanged), so when racing a manual PATCH, first writer wins — no double open and
// no duplicate reminder (notified_at idempotency).
package openscan

import (
	"context"
	"time"

	"github.com/tappi/tappi/services/game-catalog/internal/logic"
	"github.com/tappi/tappi/services/game-catalog/internal/svc"
	"github.com/tappi/tappi/services/game-catalog/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// Runner is the due-time scan loop.
type Runner struct {
	svcCtx   *svc.ServiceContext
	interval time.Duration
}

// NewRunner constructs the scan loop; interval <= 0 takes 60 seconds.
func NewRunner(svcCtx *svc.ServiceContext, interval time.Duration) *Runner {
	if interval <= 0 {
		interval = 60 * time.Second
	}
	return &Runner{svcCtx: svcCtx, interval: interval}
}

// OpenOnce scans one round of scheduled-but-not-yet-open servers, sets the due ones
// open and triggers reservation reminders;
// returns the number of servers opened this round. Per-round errors are only logged
// (retried on the next round, the loop does not exit).
func (r *Runner) OpenOnce(ctx context.Context) int {
	l := logx.WithContext(ctx)
	servers, err := r.svcCtx.AdminRepository.ListScheduledServers(200)
	if err != nil {
		l.Errorf("list scheduled servers failed: %v", err)
		return 0
	}
	now := time.Now()
	opened := 0
	for _, s := range servers {
		due, err := isDue(s.PlannedOpenAt, now)
		if err != nil {
			// Invalid schedule value (partner wrote a malformed time): do not auto-open, leave for manual handling
			l.Errorf("parse planned_open_at server=%d value=%q failed: %v", s.Id, s.PlannedOpenAt, err)
			continue
		}
		if !due {
			continue
		}
		ok, err := r.svcCtx.AdminRepository.OpenServerIfDue(s.Id, s.Status, s.PlannedOpenAt)
		if err != nil {
			l.Errorf("open server %d failed: %v", s.Id, err)
			continue
		}
		if !ok {
			continue // already opened manually / rescheduled / offline: skip
		}
		refreshed, err := r.svcCtx.AdminRepository.GetGameServer(s.Id)
		if err != nil {
			l.Errorf("reload server %d failed: %v", s.Id, err)
			continue
		}
		refreshed.Status = model.ServerStatusOpen
		// Same reminder path as a manual PATCH (notified_at guarantees a single send)
		logic.NotifyServerOpen(l, r.svcCtx, refreshed)
		logic.AuditServerAutoOpen(l, r.svcCtx, s.Id)
		opened++
	}
	if opened > 0 {
		l.Infof("openscan: opened=%d due servers", opened)
	}
	return opened
}

// Run scans periodically, exiting on ctx cancellation (process signal context, same as the fulfillment recovery).
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.OpenOnce(ctx)
		}
	}
}

// isDue decides whether the schedule has come due (RFC3339 parse; timezone offsets compared as instants).
func isDue(plannedOpenAt string, now time.Time) (bool, error) {
	if plannedOpenAt == "" {
		return false, nil
	}
	at, err := time.Parse(time.RFC3339, plannedOpenAt)
	if err != nil {
		return false, err
	}
	return !at.After(now), nil
}
