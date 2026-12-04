// Package analytics carries the logic for the GP-402 analytics query domain (funnel/
// retention/statement reconciliation) and S2S event ingestion. Queries always require
// the AdminUserIds allow-list permission (svc.IsAnalyticsAdmin); ingestion requires a strict
// X-Internal-Token comparison.
package analytics

import (
	"time"

	"github.com/tappi/tappi/services/data-panel/internal/httperr"
)

// normalizeBounds normalizes the query window: from/to accept RFC3339 or 10-char dates
// (dates expand to full-day boundaries); defaults are from=30 days ago, to=now. Returns
// (normalized from, normalized to, error). Date comparison uses strings (occurred_at is
// fixed-width RFC3339, so lexicographic order equals chronological order); identical formats
// on both sides compare correctly.
func normalizeBounds(from, to string) (string, string, error) {
	if from == "" {
		from = time.Now().AddDate(0, 0, -30).UTC().Format(time.RFC3339)
	}
	if to == "" {
		to = time.Now().UTC().Format(time.RFC3339)
	}
	if len(from) == 10 {
		from += "T00:00:00Z"
	}
	if len(to) == 10 {
		to += "T23:59:59Z"
	}
	// only accept parseable time expressions (dirty query params cannot skew the string comparison)
	f, errF := time.Parse(time.RFC3339, from)
	t, errT := time.Parse(time.RFC3339, to)
	if errF != nil || errT != nil {
		return "", "", httperr.BadRequest("from/to must be RFC3339 or YYYY-MM-DD")
	}
	if f.After(t) {
		return "", "", httperr.BadRequest("from must not be after to")
	}
	return from, to, nil
}

// isoWeekStart returns the Monday date (YYYY-MM-DD) of the ISO week (Monday-start) containing
// a given day. Week bucketing is done on the Go side (SQL week functions differ by dialect, e.g.
// SQLite strftime %W vs MySQL %x-%v with different starting days); the definition is unified to
// ISO 8601 weeks.
func isoWeekStart(day string) (string, error) {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return "", err
	}
	// Go time.Weekday: Sunday=0 … Saturday=6; ISO weeks start Monday, offset = days since Monday
	off := (int(t.Weekday()) + 6) % 7
	return t.AddDate(0, 0, -off).Format("2006-01-02"), nil
}
