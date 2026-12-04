package logic

// GP-302 multiplier reward semantics (research §5: make explicit whether the
// multiplier denotes the total or the extra amount, avoiding the "10x bonus"
// ambiguity):
//   - mode=total: total multiplier (base included), rate_bp >= 10000; extra
//     = base x (rate_bp - 10000) / 10000. E.g. 15000 = 1.5x of the total.
//   - mode=extra: extra multiplier (pure bonus), rate_bp >= 0; extra =
//     base x rate_bp / 10000. E.g. 5000 = +50% bonus.
// The base quantity comes from product config (payments-side product
// base_quantity, not client-reported); bonus quantity is rounded (floor);
// granted currency is not cash revenue and does not enter the revenue-share
// base (GP-205).
//
// Stacking rules (deterministic, explainable):
//   - If any hit activity has stackable=false: that activity runs solo —
//     among hits in the same batch pick the largest extra quantity (tie:
//     smaller id), exclude all others;
//   - Otherwise activities in the same stack_group are mutually exclusive:
//     pick the largest extra quantity within the group (tie: smaller id),
//     different groups / no group stack by summation.
// Usage limits and budget: with per_user_count > 0, skip the activity once
// its grant count for a single user reaches the limit; with global_count > 0,
// skip once the activity's total grant count reaches the limit; with
// budget_cents > 0, skip once the deduplicated sum of paid amounts in the
// granted ledger (SUM(paid_cents) WHERE status='granted', revoked rows
// excluded) reaches the limit (budget exhausted).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tappi/tappi/services/promotions/model"
)

// MultiplierSpec is the multiplier reward spec (rewards.type=multiplier).
type MultiplierSpec struct {
	Mode   string `json:"mode"`    // total | extra
	RateBp int64  `json:"rate_bp"` // basis points; total includes base (>=10000), extra is pure bonus (>=0)
}

const (
	ModeTotal = "total"
	ModeExtra = "extra"
)

// ParseMultiplierSpec parses the multiplier spec from the rewards config;
// returns nil for non-multiplier types (no multiplier reward). Returns an
// API error when invalid (draft validation and runtime share the same
// convention).
func ParseMultiplierSpec(rewards map[string]any) (*MultiplierSpec, error) {
	if len(rewards) == 0 {
		return nil, nil
	}
	if t, _ := rewards["type"].(string); t != "multiplier" {
		return nil, nil
	}
	mode, _ := rewards["mode"].(string)
	if mode != ModeTotal && mode != ModeExtra {
		return nil, newAPIError(http.StatusBadRequest, "multiplier reward mode must be total or extra")
	}
	rateBp, ok := toInt64(rewards["rate_bp"])
	if !ok {
		return nil, newAPIError(http.StatusBadRequest, "multiplier reward rate_bp must be an integer basis point value")
	}
	if mode == ModeTotal && rateBp < 10000 {
		return nil, newAPIError(http.StatusBadRequest, "total multiplier rate_bp must be >= 10000 (base included)")
	}
	if mode == ModeExtra && rateBp < 0 {
		return nil, newAPIError(http.StatusBadRequest, "extra multiplier rate_bp cannot be negative")
	}
	return &MultiplierSpec{Mode: mode, RateBp: rateBp}, nil
}

// toInt64 loosely converts a value to int64 (numbers are float64 after JSON
// decoding).
func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		if n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case int64:
		return n, true
	case int:
		return int64(n), true
	}
	return 0, false
}

// GP-303 first purchase / cumulative recharge / returning rules (F19; not
// folded into the base product multiplier — independent rule types parallel
// to multiplier, each can form its own activity or stack):
//   - first_purchase: granted once when the order fact first_purchase=true
//     (payments decides by projection: no earlier PAID/DELIVERED order for
//     the same account and game); late-arriving duplicate first-purchase
//     events are covered by the promotions ledger fallback (skip when
//     first_purchase was already granted for this account and activity).
//   - cumulative_recharge: cumulative basis = paid sum of PAID/DELIVERED
//     orders for the same account and game − refunded sum of EXECUTED
//     refunds (net amount, computed by payments at push time); thresholds
//     are ascending milestones [{cents, extra_quantity}], granted when the
//     cumulative net amount first reaches a threshold (idempotency key
//     includes the threshold index); when a refund drops the net amount
//     below an already-granted threshold → that threshold's grant is set
//     to revoked (recomputed at evaluation time, consumption before
//     revocation is not clawed back).
//   - returning: the audience targeting mechanism (audience.type +
//     audience_type on the evaluation request) is in place as of GP-302;
//     the returning-audience decision source (account x game login activity
//     facts, reported on courier-adapter session issuance) is built; at
//     evaluation time the absence threshold configured on the activity
//     (audience.returning_threshold_days) decides — hit when previously
//     active and already absent for >= the threshold before this return.
//     Default threshold 30 days, overridden per activity by ops; the
//     mechanism layer does not hardcode business values (values follow
//     config).

// FirstPurchaseSpec is the first purchase reward spec.
type FirstPurchaseSpec struct {
	ExtraQuantity int64 `json:"extra_quantity"` // first purchase bonus quantity
}

// ParseFirstPurchaseSpec parses the first_purchase spec.
func ParseFirstPurchaseSpec(rewards map[string]any) (*FirstPurchaseSpec, error) {
	if t, _ := rewards["type"].(string); t != model.RuleTypeFirstPurchase {
		return nil, nil
	}
	q, ok := toInt64(rewards["extra_quantity"])
	if !ok || q <= 0 {
		return nil, newAPIError(http.StatusBadRequest, "first purchase reward extra_quantity must be a positive integer")
	}
	return &FirstPurchaseSpec{ExtraQuantity: q}, nil
}

// CumulativeThreshold is a cumulative recharge threshold.
type CumulativeThreshold struct {
	Cents         int64 `json:"cents"`          // cumulative net amount gate (smallest currency unit)
	ExtraQuantity int64 `json:"extra_quantity"` // bonus quantity granted on reaching the threshold
}

// CumulativeSpec is the cumulative recharge reward spec (thresholds
// ascending).
type CumulativeSpec struct {
	Thresholds []CumulativeThreshold `json:"thresholds"`
}

// ParseCumulativeSpec parses the cumulative_recharge spec (thresholds must
// be ascending and positive).
func ParseCumulativeSpec(rewards map[string]any) (*CumulativeSpec, error) {
	if t, _ := rewards["type"].(string); t != model.RuleTypeCumulative {
		return nil, nil
	}
	raw, _ := rewards["thresholds"].([]any)
	if len(raw) == 0 {
		return nil, newAPIError(http.StatusBadRequest, "cumulative recharge reward thresholds cannot be empty")
	}
	var prev int64 = -1
	spec := &CumulativeSpec{Thresholds: make([]CumulativeThreshold, 0, len(raw))}
	for i, item := range raw {
		m, _ := item.(map[string]any)
		cents, ok1 := toInt64(m["cents"])
		qty, ok2 := toInt64(m["extra_quantity"])
		if !ok1 || !ok2 || cents <= 0 || qty <= 0 {
			return nil, newAPIError(http.StatusBadRequest, "cumulative recharge threshold cents/extra_quantity must be positive integers")
		}
		if cents <= prev {
			return nil, newAPIError(http.StatusBadRequest, "cumulative recharge thresholds must be strictly ascending by cents without duplicates")
		}
		prev = cents
		spec.Thresholds = append(spec.Thresholds, CumulativeThreshold{Cents: cents, ExtraQuantity: qty})
		_ = i
	}
	return spec, nil
}

// triggerSpec is the trigger condition (type=order + min_amount_cents).
type triggerSpec struct {
	Type           string `json:"type"`
	MinAmountCents int64  `json:"min_amount_cents"`
}

func parseTrigger(trigger map[string]any) (triggerSpec, error) {
	spec := triggerSpec{Type: "order"}
	if len(trigger) == 0 {
		return spec, nil
	}
	if t, _ := trigger["type"].(string); t != "" {
		if t != "order" {
			return spec, newAPIError(http.StatusBadRequest, "trigger type only supports order")
		}
		spec.Type = t
	}
	if v, ok := trigger["min_amount_cents"]; ok {
		n, ok := toInt64(v)
		if !ok || n < 0 {
			return spec, newAPIError(http.StatusBadRequest, "trigger min_amount_cents must be a non-negative integer")
		}
		spec.MinAmountCents = n
	}
	return spec, nil
}

// limitsSpec holds usage limits and budget (all consumed at runtime:
// per_user_count / global_count / budget_cents). budget_cents semantics =
// the cap on the **deduplicated order paid amount** this activity can drive:
// granted currency has no monetary value, GMV (sum of order paid amounts)
// is the only computable measure of activity impact, consistent with the
// amount basis of the GP-402 reward_granted event; 0 = no budget.
type limitsSpec struct {
	PerUserCount int64
	GlobalCount  int64
	BudgetCents  int64
}

func parseLimits(limits map[string]any) (limitsSpec, error) {
	var spec limitsSpec
	if len(limits) == 0 {
		return spec, nil
	}
	if v, ok := limits["per_user_count"]; ok {
		n, ok := toInt64(v)
		if !ok || n < 0 {
			return spec, newAPIError(http.StatusBadRequest, "usage limit per_user_count must be a non-negative integer")
		}
		spec.PerUserCount = n
	}
	if v, ok := limits["global_count"]; ok {
		n, ok := toInt64(v)
		if !ok || n < 0 {
			return spec, newAPIError(http.StatusBadRequest, "usage limit global_count must be a non-negative integer")
		}
		spec.GlobalCount = n
	}
	if v, ok := limits["budget_cents"]; ok {
		n, ok := toInt64(v)
		if !ok || n < 0 {
			return spec, newAPIError(http.StatusBadRequest, "budget budget_cents must be a non-negative integer")
		}
		spec.BudgetCents = n
	}
	return spec, nil
}

// bonusQuantity computes the extra bonus quantity per semantics (floor).
func (s *MultiplierSpec) bonusQuantity(base int64) int64 {
	if base <= 0 {
		return 0
	}
	if s.Mode == ModeTotal {
		return base * (s.RateBp - 10000) / 10000
	}
	return base * s.RateBp / 10000
}

// candidate is a runtime-hit activity candidate (snapshot + parsed specs and
// extra quantity). Since GP-303 a candidate can be one of three rule types:
// multiplier (extra quantity computed from the multiplier), first_purchase
// (fixed bonus, first purchase orders only), cumulative_recharge (one
// candidate per reached threshold, Milestone is the threshold index).
type candidate struct {
	ActivityId    int64
	Version       int64
	Config        map[string]any
	RuleType      string             // model.RuleType*
	Spec          *MultiplierSpec    // multiplier only
	First         *FirstPurchaseSpec // first purchase only
	Cumulative    *CumulativeSpec    // cumulative recharge only
	Milestone     int64              // cumulative recharge threshold index
	Trigger       triggerSpec
	Limits        limitsSpec
	Stackable     bool
	StackGroup    string
	BaseQuantity  int64
	ExtraQuantity int64
}

// bonusKey is the sort key: extra quantity first, larger wins; ties broken
// by the smaller activity id (deterministic).
func (c *candidate) bonusKey() (int64, int64) { return c.ExtraQuantity, -c.ActivityId }

// activityGroup aggregates candidates of the same activity (one cumulative
// recharge activity can yield multiple threshold candidates; stacking
// arbitration is per activity — when the activity wins, all its threshold
// candidates are granted).
type activityGroup struct {
	activityId int64
	stackable  bool
	stackGroup string
	total      int64 // activity total extra quantity (for stacking comparison)
	members    []*candidate
}

// resolveStack performs stacking arbitration (aggregated per activity):
// returns all candidates of winning activities plus exclusion details
// (activity_id → reason).
func resolveStack(cands []*candidate) (winners []*candidate, excluded map[int64]string) {
	excluded = map[int64]string{}
	if len(cands) == 0 {
		return nil, excluded
	}
	byActivity := map[int64]*activityGroup{}
	var order []int64
	for _, c := range cands {
		g, ok := byActivity[c.ActivityId]
		if !ok {
			g = &activityGroup{activityId: c.ActivityId, stackable: c.Stackable,
				stackGroup: c.StackGroup}
			byActivity[c.ActivityId] = g
			order = append(order, c.ActivityId)
		}
		g.total += c.ExtraQuantity
		g.members = append(g.members, c)
	}
	groups := make([]*activityGroup, 0, len(order))
	for _, id := range order {
		groups = append(groups, byActivity[id])
	}
	// Rule 1: any stackable=false → runs solo (largest total extra quantity,
	// tie: smaller id)
	var solo *activityGroup
	for _, g := range groups {
		if g.stackable && !betterGroup(g, solo) {
			continue
		}
		if !g.stackable && (solo == nil || betterGroup(g, solo)) {
			solo = g
		}
	}
	if solo != nil {
		for _, g := range groups {
			if g.activityId == solo.activityId {
				continue
			}
			reason := "excluded-by-non-stackable"
			if !g.stackable {
				reason = "stack-group-conflict"
			}
			excluded[g.activityId] = reason
		}
		return solo.members, excluded
	}
	// Rule 2: the same stack_group is mutually exclusive; pick the largest
	// total extra quantity within the group; different groups / no group
	// stack. Activities without a group (empty stack_group) each form their
	// own group — "no group can stack" means they are mutually exclusive
	// with nobody, so the empty string must not serve as a shared group key
	// (otherwise two groupless activities would conflict with each other).
	byStackGroup := map[string][]*activityGroup{}
	var stackOrder []string
	for _, g := range groups {
		key := g.stackGroup
		if key == "" {
			key = fmt.Sprintf("__nogroup_%d", g.activityId)
		}
		if _, ok := byStackGroup[key]; !ok {
			stackOrder = append(stackOrder, key)
		}
		byStackGroup[key] = append(byStackGroup[key], g)
	}
	for _, sg := range stackOrder {
		members := byStackGroup[sg]
		best := members[0]
		for _, g := range members[1:] {
			if betterGroup(g, best) {
				best = g
			}
		}
		winners = append(winners, best.members...)
		for _, g := range members {
			if g.activityId != best.activityId {
				excluded[g.activityId] = "stack-group-conflict"
			}
		}
	}
	return winners, excluded
}

func betterGroup(a, b *activityGroup) bool {
	if b == nil {
		return true
	}
	if a.total != b.total {
		return a.total > b.total
	}
	return a.activityId < b.activityId // smaller id wins
}

// parseSnapshot parses the version snapshot JSON (the full config frozen at
// publish time).
func parseSnapshot(raw string) (map[string]any, error) {
	var cfg map[string]any
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, fmt.Errorf("parse version snapshot: %w", err)
	}
	return cfg, nil
}

func snapshotString(cfg map[string]any, key string) string {
	s, _ := cfg[key].(string)
	return s
}

func snapshotInts(cfg map[string]any, key string) []int64 {
	raw, _ := cfg[key].([]any)
	out := make([]int64, 0, len(raw))
	for _, v := range raw {
		if n, ok := toInt64(v); ok {
			out = append(out, n)
		}
	}
	return out
}

func snapshotMap(cfg map[string]any, key string) map[string]any {
	m, _ := cfg[key].(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

func snapshotBool(cfg map[string]any, key string) bool {
	b, _ := cfg[key].(bool)
	return b
}

// periodCovers decides whether the activity period covers the paid time
// (RFC3339 with timezone; inclusive on both ends, second-granularity string
// comparison same convention as GP-301 validate — snapshots hold normalized
// RFC3339).
func periodCovers(cfg map[string]any, paidAt string) bool {
	start := snapshotString(cfg, "start_at")
	end := snapshotString(cfg, "end_at")
	if start != "" && paidAt < start {
		return false
	}
	if end != "" && paidAt > end {
		return false
	}
	return true
}

// Audience types (audience.type): empty/all means everyone; returning means
// returning players (GP-303, decision source is the account x game activity
// record; at evaluation time the label is computed from the absence
// threshold and then compared).
const (
	AudienceAll       = "all"
	AudienceReturning = "returning"

	// defaultReturningThresholdDays is the default returning absence
	// threshold (ops can override per activity via
	// audience.returning_threshold_days); business values are not hardcoded
	// here, values follow config.
	defaultReturningThresholdDays = 30
	// maxReturningThresholdDays is the cap on the returning threshold
	// (3650 days).
	maxReturningThresholdDays = 3650
)

// validateAudience validates the audience config at draft time. Empty/all
// type means everyone; other types (including returning, new_user, etc.)
// are opaque audience labels (matchTarget compares by string equality with
// the label carried on the evaluation request), not whitelisted here; only
// returning's absence threshold must be 1..3650 days (default 30, validated
// at draft time, same convention in the published snapshot).
func validateAudience(aud map[string]any) error {
	if aud == nil {
		return nil
	}
	if t, _ := aud["type"].(string); t == AudienceReturning {
		if v, ok := aud["returning_threshold_days"]; ok {
			days, ok := toInt64(v)
			if !ok || days < 1 || days > maxReturningThresholdDays {
				return newAPIError(http.StatusBadRequest, "returning threshold must be 1-3650 days")
			}
		}
	}
	return nil
}

// returningThresholdDays reads the returning absence threshold from the
// activity snapshot (default 30 days; invalid values fall back to the
// default, fail-closed semantics are carried by the hit decision on the
// evaluate side).
func returningThresholdDays(cfg map[string]any) int {
	aud := snapshotMap(cfg, "audience")
	if v, ok := aud["returning_threshold_days"]; ok {
		if d, ok := toInt64(v); ok && d >= 1 && d <= maxReturningThresholdDays {
			return int(d)
		}
	}
	return defaultReturningThresholdDays
}

// matchTarget decides server/channel/game/audience hits. Audience: an empty
// or "all" audience.type applies to everyone; targeted audiences (e.g.
// new_user/returning) require the evaluation request to carry a player
// audience label equal to the configured one (absent by default = no hit,
// fail-closed, no grant).
func matchTarget(cfg map[string]any, gameID string, serverID int64, channel, playerSegment string) error {
	if snapshotString(cfg, "game_id") != gameID {
		return fmt.Errorf("game mismatch")
	}
	if ids := snapshotInts(cfg, "server_ids"); len(ids) > 0 {
		hit := false
		for _, id := range ids {
			if id == serverID {
				hit = true
				break
			}
		}
		if !hit {
			return fmt.Errorf("server not in range")
		}
	}
	if ch := snapshotString(cfg, "channel"); ch != "" && ch != channel {
		return fmt.Errorf("channel mismatch")
	}
	aud := snapshotMap(cfg, "audience")
	t, _ := aud["type"].(string)
	if t != "" && t != "all" && t != strings.TrimSpace(playerSegment) {
		return fmt.Errorf("audience mismatch")
	}
	return nil
}
