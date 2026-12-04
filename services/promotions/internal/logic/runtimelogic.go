package logic

// GP-301 runtime consumption of activity snapshots (the player/game-server
// read side did not exist before — the config domain was write-only, leaving
// nothing to consume after ops published). Runtime always reads **published
// version snapshots** (current_version ⋈ activity_versions; mutable draft
// rows are never read, so editing a draft cannot affect the running version);
// the window is judged as instants (RFC3339 parsed into times and compared,
// safe across timezone offsets — string comparison is unreliable when
// "+08:00" and "Z" mix; snapshots that fail to parse or are inverted are
// skipped and not displayed, fail-closed); audience-targeted activities
// (audience.type other than all) never appear in lists without player
// context (targeted reach goes through the reward evaluation channel, not
// leaked via the display surface).

import (
	"time"

	"github.com/tappi/tappi/services/promotions/internal/svc"
	"github.com/tappi/tappi/services/promotions/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

// ListRuntimeActivities is the player-facing activity list: display
// summaries of the game's published, in-window, all-audience (audience.type
// empty/all) activities. Budget (budget_cents) is a finance concern and is
// not sent to players.
func ListRuntimeActivities(svcCtx *svc.ServiceContext, l logx.Logger, gameID string, now time.Time) []types.RuntimeActivity {
	published, err := svcCtx.ActivityDB.ListPublishedSnapshots(gameID)
	if err != nil {
		l.Errorf("list published snapshots game=%s failed: %v", gameID, err)
		return []types.RuntimeActivity{}
	}
	items := make([]types.RuntimeActivity, 0, len(published))
	for _, p := range published {
		cfg, err := parseSnapshot(p.Snapshot)
		if err != nil {
			l.Errorf("parse snapshot activity=%d: %v", p.ActivityId, err)
			continue
		}
		if !runtimeWindowCovers(cfg, now) {
			continue
		}
		aud := snapshotMap(cfg, "audience")
		if t, _ := aud["type"].(string); t != "" && t != "all" {
			continue
		}
		limits := snapshotMap(cfg, "limits")
		delete(limits, "budget_cents")
		items = append(items, types.RuntimeActivity{
			Id:         p.ActivityId,
			Version:    p.Version,
			Name:       snapshotString(cfg, "name"),
			StartAt:    snapshotString(cfg, "start_at"),
			EndAt:      snapshotString(cfg, "end_at"),
			Stackable:  snapshotBool(cfg, "stackable"),
			StackGroup: snapshotString(cfg, "stack_group"),
			Rewards:    snapshotMap(cfg, "rewards"),
			Limits:     limits,
		})
	}
	return items
}

// ListRuntimeSnapshots is the game-server-facing activity snapshot list:
// same window judgment, returns the raw snapshot (the full config including
// audience/trigger details, for the game server to consume with its own
// player context).
func ListRuntimeSnapshots(svcCtx *svc.ServiceContext, l logx.Logger, gameID string, now time.Time) []types.RuntimeSnapshot {
	published, err := svcCtx.ActivityDB.ListPublishedSnapshots(gameID)
	if err != nil {
		l.Errorf("list published snapshots game=%s failed: %v", gameID, err)
		return []types.RuntimeSnapshot{}
	}
	items := make([]types.RuntimeSnapshot, 0, len(published))
	for _, p := range published {
		cfg, err := parseSnapshot(p.Snapshot)
		if err != nil {
			l.Errorf("parse snapshot activity=%d: %v", p.ActivityId, err)
			continue
		}
		if !runtimeWindowCovers(cfg, now) {
			continue
		}
		items = append(items, types.RuntimeSnapshot{
			ActivityId: p.ActivityId,
			Version:    p.Version,
			Snapshot:   []byte(p.Snapshot),
		})
	}
	return items
}

// runtimeWindowCovers judges the window as instants: start ≤ now ≤ end
// (inclusive on both ends, the same rule as the evaluation channel's
// periodCovers, but compared in the time domain, safe across timezone
// offsets).
func runtimeWindowCovers(cfg map[string]any, now time.Time) bool {
	start, err := time.Parse(time.RFC3339, snapshotString(cfg, "start_at"))
	if err != nil {
		return false
	}
	end, err := time.Parse(time.RFC3339, snapshotString(cfg, "end_at"))
	if err != nil {
		return false
	}
	return !start.After(now) && !end.Before(now)
}
