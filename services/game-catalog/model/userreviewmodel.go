package model

// GP-401 game reviews (F04) and favorites (F05): player ratings, long
// reviews, review reports, dev replies, and favorite games. Tables are
// created in CreateAdminTables (same batch as servers/reservations); CRUD
// lives in this file (same shape as servermodel.go: methods hang off
// *AdminModel; ownership checks live in the logic layer). Naming avoids the
// existing submission-review domain (game_reviews/GameReview/ListReviews are
// the moderation queue; player long reviews always use the UserReview
// prefix).

import (
	"database/sql"
	"errors"
	"strings"
)

// queryer is the in-transaction query surface (same shape for *sql.DB and
// *sql.Tx; shared by the vote transactions).
type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

// Review report statuses (same three states as community reports:
// pending/dismissed/resolved).
const (
	ReviewReportPending   = "pending"
	ReviewReportDismissed = "dismissed"
	ReviewReportResolved  = "resolved"
)

// The sentinels ErrUserReviewNotFound / ErrUserReviewExists /
// ErrReviewReportNotFound live in adminmodel.go alongside the other domain
// sentinels.

// RatingSummary is the rating aggregate (1-5 star average + count;
// no ratings → count=0 average=0).
type RatingSummary struct {
	Average float64 `json:"average"`
	Count   int64   `json:"count"`
}

// UserReview is a player long review (one review per game,
// UNIQUE(game_id,user_id)); the single dev reply hangs directly on columns
// (the official reply is updated overwrite-style, no threading). Non-empty
// DeletedAt = removed by moderation (soft delete: hidden from the public
// list, the author can re-review to revive it, admins can restore it).
type UserReview struct {
	Id         int64  `json:"id"`
	GameId     string `json:"game_id"`
	UserId     int64  `json:"user_id"`
	Rating     int    `json:"rating"` // the author's current rating (0=unrated; list LEFT JOINs the ratings table)
	Content    string `json:"content"`
	DevReply   string `json:"dev_reply"`
	DevReplyBy int64  `json:"dev_reply_by"`
	DevReplyAt string `json:"dev_reply_at"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	DeletedAt  string `json:"deleted_at"`
	Votes      int64  `json:"votes"` // helpful-vote count (derived by the list COUNT)
}

// ReviewReport is a long-review report (UNIQUE(reporter_id,review_id): one
// report per reporter per review).
type ReviewReport struct {
	Id         int64  `json:"id"`
	ReviewId   int64  `json:"review_id"`
	GameId     string `json:"game_id"`
	ReporterId int64  `json:"reporter_id"`
	Reason     string `json:"reason"`
	Status     string `json:"status"`
	HandledBy  int64  `json:"handled_by"`
	CreatedAt  string `json:"created_at"`
	HandledAt  string `json:"handled_at"`
}

// GameFavorite is a favorited game (composite primary key, idempotent).
type GameFavorite struct {
	GameId    string `json:"game_id"`
	UserId    int64  `json:"user_id"`
	CreatedAt string `json:"created_at"`
}

// ---- player ratings (F04) ----

// UpsertUserRating writes/overwrites a rating (1-5 validated by the logic
// layer). A hit UPDATE overwrites, a miss INSERTs, and a primary-key clash
// (concurrent first rating) falls back to UPDATE — no difference between
// dialects.
func (m *AdminModel) UpsertUserRating(gameId string, userId int64, rating int) error {
	now := nowUTC()
	res, err := m.db.Exec(
		`UPDATE game_ratings SET rating = ?, updated_at = ? WHERE game_id = ? AND user_id = ?`,
		rating, now, gameId, userId,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	if _, err := m.db.Exec(
		`INSERT INTO game_ratings (game_id, user_id, rating, updated_at) VALUES (?, ?, ?, ?)`,
		gameId, userId, rating, now,
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			_, err = m.db.Exec(
				`UPDATE game_ratings SET rating = ?, updated_at = ? WHERE game_id = ? AND user_id = ?`,
				rating, now, gameId, userId,
			)
		}
		return err
	}
	return nil
}

// GetRatingSummary returns the rating aggregate (AVG over an empty set is
// NULL → 0).
func (m *AdminModel) GetRatingSummary(gameId string) (*RatingSummary, error) {
	var count int64
	var avg sql.NullFloat64
	err := m.db.QueryRow(
		`SELECT COUNT(*), AVG(rating) FROM game_ratings WHERE game_id = ?`, gameId,
	).Scan(&count, &avg)
	if err != nil {
		return nil, err
	}
	s := &RatingSummary{Count: count}
	if avg.Valid {
		s.Average = avg.Float64
	}
	return s, nil
}

// GetUserRating returns one user's current rating (unrated → 0, nil).
func (m *AdminModel) GetUserRating(gameId string, userId int64) (int, error) {
	var rating int
	err := m.db.QueryRow(
		`SELECT rating FROM game_ratings WHERE game_id = ? AND user_id = ?`, gameId, userId,
	).Scan(&rating)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return rating, nil
}

// ---- player long reviews (F04) ----

const userReviewColumns = "id, game_id, user_id, content, dev_reply, dev_reply_by, dev_reply_at, created_at, updated_at, deleted_at"

// scanUserReview appends the trailing rating column (the list JOINs the
// ratings table with COALESCE 0; the single fetch does not JOIN).
func scanUserReview(r *UserReview) []any {
	return []any{&r.Id, &r.GameId, &r.UserId, &r.Content, &r.DevReply, &r.DevReplyBy, &r.DevReplyAt, &r.CreatedAt, &r.UpdatedAt, &r.DeletedAt}
}

func scanUserReviewWithRating(r *UserReview) []any {
	return append(scanUserReview(r), &r.Rating, &r.Votes)
}

// CreateUserReview creates a long review (one review per game; the duplicate
// 409 semantic is raised via the sentinel). When the unique key hits an
// already-removed soft-deleted record, that row is revived (author re-review
// = overwrite the content and clear the soft-delete mark, created_at keeps
// the first time); otherwise ErrUserReviewExists is raised.
func (m *AdminModel) CreateUserReview(r *UserReview) (*UserReview, error) {
	now := nowUTC()
	res, err := m.db.Exec(
		`INSERT INTO game_user_reviews (game_id, user_id, content, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		r.GameId, r.UserId, r.Content, now, now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			if revived := m.reviveDeletedReview(r.GameId, r.UserId, r.Content, now); revived != nil {
				return revived, nil
			}
			return nil, ErrUserReviewExists
		}
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	r.Id = id
	r.CreatedAt = now
	r.UpdatedAt = now
	return r, nil
}

// reviveDeletedReview revives a soft-deleted review (author re-review path):
// overwrites the content and clears deleted_at. Returns nil when it hits a
// non-soft-deleted row (0 rows affected); the caller then handles it as
// ErrUserReviewExists.
func (m *AdminModel) reviveDeletedReview(gameID string, userID int64, content, now string) *UserReview {
	res, err := m.db.Exec(
		`UPDATE game_user_reviews SET content = ?, deleted_at = '', updated_at = ?
		 WHERE game_id = ? AND user_id = ? AND deleted_at <> ''`,
		content, now, gameID, userID)
	if err != nil {
		return nil
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	return m.getUserReviewByGameUser(gameID, userID)
}

// getUserReviewByGameUser reads back the one-review-per-game row (the revive
// path reuses the unique key for locating it).
func (m *AdminModel) getUserReviewByGameUser(gameID string, userID int64) *UserReview {
	var r UserReview
	if err := m.db.QueryRow(
		`SELECT `+userReviewColumns+` FROM game_user_reviews WHERE game_id = ? AND user_id = ?`,
		gameID, userID,
	).Scan(scanUserReview(&r)...); err != nil {
		return nil
	}
	return &r
}

// GetUserReview fetches by primary key (no rating JOIN; a light query for
// author/ownership checks).
func (m *AdminModel) GetUserReview(id int64) (*UserReview, error) {
	var r UserReview
	err := m.db.QueryRow(
		`SELECT `+userReviewColumns+` FROM game_user_reviews WHERE id = ?`, id,
	).Scan(scanUserReview(&r)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListUserReviewsByGame lists the public long reviews (with the author-rating
// LEFT JOIN and helpful-vote COUNT derivation; only non-removed reviews —
// soft-deleted ones stay hidden). byVotes=true orders by votes descending
// (ties: newer first), otherwise newest first. Returns (items, total).
func (m *AdminModel) ListUserReviewsByGame(gameId string, limit, offset int, byVotes bool) ([]*UserReview, int, error) {
	var total int
	if err := m.db.QueryRow(
		`SELECT COUNT(*) FROM game_user_reviews WHERE game_id = ? AND deleted_at = ''`, gameId,
	).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "r.id DESC"
	if byVotes {
		order = "votes DESC, r.id DESC"
	}
	rows, err := m.db.Query(
		`SELECT r.id, r.game_id, r.user_id, r.content, r.dev_reply, r.dev_reply_by, r.dev_reply_at, r.created_at, r.updated_at, r.deleted_at, COALESCE(g.rating, 0),
			(SELECT COUNT(*) FROM review_votes v WHERE v.review_id = r.id) AS votes
		 FROM game_user_reviews r LEFT JOIN game_ratings g ON g.game_id = r.game_id AND g.user_id = r.user_id
		 WHERE r.game_id = ? AND r.deleted_at = '' ORDER BY `+order+` LIMIT ? OFFSET ?`,
		gameId, limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]*UserReview, 0, 8)
	for rows.Next() {
		var r UserReview
		if err := rows.Scan(scanUserReviewWithRating(&r)...); err != nil {
			return nil, 0, err
		}
		out = append(out, &r)
	}
	return out, total, rows.Err()
}

// VoteReview adds a helpful vote to a long review (one vote per user per
// review): the review must exist, belong to the game, and not be removed
// (otherwise ErrUserReviewNotFound); repeat votes by the same user are
// idempotent (IGNORE never double-counts) and the latest count is returned.
// A transaction keeps "existence check + insert vote + count" atomic.
func (m *AdminModel) VoteReview(gameId string, reviewId, userId int64) (int64, error) {
	tx, err := m.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := reviewVotable(tx, gameId, reviewId); err != nil {
		return 0, err
	}
	now := nowUTC()
	if _, err := tx.Exec(
		`INSERT OR IGNORE INTO review_votes (review_id, user_id, created_at) VALUES (?, ?, ?)`,
		reviewId, userId, now,
	); err != nil {
		if _, err2 := tx.Exec(
			`INSERT IGNORE INTO review_votes (review_id, user_id, created_at) VALUES (?, ?, ?)`,
			reviewId, userId, now,
		); err2 != nil {
			return 0, err2
		}
	}
	votes, err := reviewVoteCount(tx, reviewId)
	if err != nil {
		return 0, err
	}
	return votes, tx.Commit()
}

// UnvoteReview removes a helpful vote (idempotent: no prior vote deletes 0
// rows) and returns the latest count.
func (m *AdminModel) UnvoteReview(gameId string, reviewId, userId int64) (int64, error) {
	tx, err := m.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := reviewVotable(tx, gameId, reviewId); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(
		`DELETE FROM review_votes WHERE review_id = ? AND user_id = ?`, reviewId, userId,
	); err != nil {
		return 0, err
	}
	votes, err := reviewVoteCount(tx, reviewId)
	if err != nil {
		return 0, err
	}
	return votes, tx.Commit()
}

// reviewVotable checks the review is votable (exists, belongs to the game,
// not removed); otherwise the sentinel is raised.
func reviewVotable(q queryer, gameId string, reviewId int64) error {
	var exists int
	err := q.QueryRow(
		`SELECT 1 FROM game_user_reviews WHERE id = ? AND game_id = ? AND deleted_at = ''`, reviewId, gameId,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserReviewNotFound
	}
	return err
}

// reviewVoteCount counts the helpful votes of one long review.
func reviewVoteCount(q queryer, reviewId int64) (int64, error) {
	var votes int64
	if err := q.QueryRow(
		`SELECT COUNT(*) FROM review_votes WHERE review_id = ?`, reviewId,
	).Scan(&votes); err != nil {
		return 0, err
	}
	return votes, nil
}

// UpdateUserReview lets the author edit a review (content overwritten,
// updated_at advanced; removed reviews are no longer editable — they are
// hidden from the public view, and the author should re-review to revive
// rather than edit the old one).
func (m *AdminModel) UpdateUserReview(id int64, content string) (*UserReview, error) {
	now := nowUTC()
	res, err := m.db.Exec(
		`UPDATE game_user_reviews SET content = ?, updated_at = ? WHERE id = ? AND deleted_at = ''`,
		content, now, id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// MySQL RowsAffected counts only changed rows: unchanged content still
		// counts as a successful update, so read back to verify existence
		if _, err := m.GetUserReview(id); err != nil {
			return nil, err
		}
	}
	return m.GetUserReview(id)
}

// DeleteUserReview implements the moderation "remove review" action: soft
// delete (sets deleted_at; hidden from the public list, content kept for
// restore and audit; the author can re-review to revive it, admins can
// restore it).
func (m *AdminModel) DeleteUserReview(id int64) error {
	_, err := m.db.Exec(
		`UPDATE game_user_reviews SET deleted_at = ? WHERE id = ? AND deleted_at = ''`,
		nowUTC(), id,
	)
	return err
}

// RestoreUserReview restores a removed review (clears the soft-delete mark);
// returns whether it hit a removed record (not removed/missing → false).
func (m *AdminModel) RestoreUserReview(id int64) (bool, error) {
	res, err := m.db.Exec(
		`UPDATE game_user_reviews SET deleted_at = '', updated_at = ? WHERE id = ? AND deleted_at <> ''`,
		nowUTC(), id,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UpsertDevReply writes the dev reply (overwrite-style: one official reply
// per review, updatable; removed reviews can no longer be replied to).
func (m *AdminModel) UpsertDevReply(id, by int64, content string) (*UserReview, error) {
	now := nowUTC()
	if _, err := m.db.Exec(
		`UPDATE game_user_reviews SET dev_reply = ?, dev_reply_by = ?, dev_reply_at = ?, updated_at = ? WHERE id = ? AND deleted_at = ''`,
		content, by, now, now, id,
	); err != nil {
		return nil, err
	}
	return m.GetUserReview(id)
}

// ---- review reports (F04) ----

const reviewReportColumns = "id, review_id, game_id, reporter_id, reason, status, handled_by, created_at, handled_at"

func scanReviewReport(r *ReviewReport) []any {
	return []any{&r.Id, &r.ReviewId, &r.GameId, &r.ReporterId, &r.Reason, &r.Status, &r.HandledBy, &r.CreatedAt, &r.HandledAt}
}

// CreateReviewReport creates a report (UNIQUE(reporter_id,review_id)
// idempotent: a duplicate report returns the existing record with
// created=false, the same INSERT OR IGNORE semantics as server-open
// reservations).
func (m *AdminModel) CreateReviewReport(r *ReviewReport) (*ReviewReport, bool, error) {
	now := nowUTC()
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO review_reports (review_id, game_id, reporter_id, reason, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		r.ReviewId, r.GameId, r.ReporterId, r.Reason, ReviewReportPending, now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			res, err = m.db.Exec(
				`INSERT IGNORE INTO review_reports (review_id, game_id, reporter_id, reason, status, created_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				r.ReviewId, r.GameId, r.ReporterId, r.Reason, ReviewReportPending, now,
			)
		}
		if err != nil {
			return nil, false, err
		}
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if id, err := res.LastInsertId(); err == nil && id > 0 {
			r.Id = id
		}
		r.Status = ReviewReportPending
		r.CreatedAt = now
		return r, true, nil
	}
	existing, err := m.getReviewReport(r.ReporterId, r.ReviewId)
	return existing, false, err
}

// getReviewReport fetches an existing report by (reporter_id, review_id)
// (idempotent read-back).
func (m *AdminModel) getReviewReport(reporterId, reviewId int64) (*ReviewReport, error) {
	var r ReviewReport
	err := m.db.QueryRow(
		`SELECT `+reviewReportColumns+` FROM review_reports WHERE reporter_id = ? AND review_id = ?`,
		reporterId, reviewId,
	).Scan(scanReviewReport(&r)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReviewReportNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// GetReviewReport fetches a report by primary key.
func (m *AdminModel) GetReviewReport(id int64) (*ReviewReport, error) {
	var r ReviewReport
	err := m.db.QueryRow(
		`SELECT `+reviewReportColumns+` FROM review_reports WHERE id = ?`, id,
	).Scan(scanReviewReport(&r)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrReviewReportNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListReviewReports lists the moderation report queue (empty status = all;
// newest first).
func (m *AdminModel) ListReviewReports(status string, limit, offset int) ([]*ReviewReport, int, error) {
	q := `SELECT COUNT(*) FROM review_reports`
	args := []any{}
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	var total int
	if err := m.db.QueryRow(q, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q = `SELECT ` + reviewReportColumns + ` FROM review_reports`
	if status != "" {
		q += ` WHERE status = ?`
	}
	q += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := m.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]*ReviewReport, 0, 8)
	for rows.Next() {
		var r ReviewReport
		if err := rows.Scan(scanReviewReport(&r)...); err != nil {
			return nil, 0, err
		}
		out = append(out, &r)
	}
	return out, total, rows.Err()
}

// DecideReviewReportIfPending decides only pending reports (TOCTOU
// conditional update; returns whether it hit).
func (m *AdminModel) DecideReviewReportIfPending(id, handledBy int64, status string) (bool, error) {
	res, err := m.db.Exec(
		`UPDATE review_reports SET status = ?, handled_by = ?, handled_at = ? WHERE id = ? AND status = ?`,
		status, handledBy, nowUTC(), id, ReviewReportPending,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	// MySQL counts only changed rows: pending→pending cannot happen (the
	// status always changes), so 0 means not pending
	return n == 1, nil
}

// ResolvePendingReportsForReview bulk-resolves the remaining pending reports
// of a review after it is removed (the queue keeps no dangling pending items
// pointing at a deleted review).
func (m *AdminModel) ResolvePendingReportsForReview(reviewId, handledBy int64) error {
	_, err := m.db.Exec(
		`UPDATE review_reports SET status = ?, handled_by = ?, handled_at = ? WHERE review_id = ? AND status = ?`,
		ReviewReportResolved, handledBy, nowUTC(), reviewId, ReviewReportPending,
	)
	return err
}

// ListPendingReportersByReview lists the reporters of a review's pending
// reports (deduplicated). Fetched before the bulk resolution as the audience
// for disposition-result notifications (GP-401 reporter notification loop).
func (m *AdminModel) ListPendingReportersByReview(reviewId int64) ([]int64, error) {
	rows, err := m.db.Query(
		`SELECT DISTINCT reporter_id FROM review_reports WHERE review_id = ? AND status = ?`,
		reviewId, ReviewReportPending,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, 2)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---- favorite games (F05) ----

// AddFavorite favorites a game (idempotent: a duplicate favorite returns the
// existing row with created=false).
func (m *AdminModel) AddFavorite(gameId string, userId int64) (*GameFavorite, bool, error) {
	now := nowUTC()
	res, err := m.db.Exec(
		`INSERT OR IGNORE INTO game_favorites (game_id, user_id, created_at) VALUES (?, ?, ?)`,
		gameId, userId, now,
	)
	if err != nil {
		if strings.Contains(err.Error(), "syntax") || strings.Contains(err.Error(), "near") {
			res, err = m.db.Exec(
				`INSERT IGNORE INTO game_favorites (game_id, user_id, created_at) VALUES (?, ?, ?)`,
				gameId, userId, now,
			)
		}
		if err != nil {
			return nil, false, err
		}
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return &GameFavorite{GameId: gameId, UserId: userId, CreatedAt: now}, true, nil
	}
	existing, err := m.getFavorite(gameId, userId)
	return existing, false, err
}

func (m *AdminModel) getFavorite(gameId string, userId int64) (*GameFavorite, error) {
	var f GameFavorite
	err := m.db.QueryRow(
		`SELECT game_id, user_id, created_at FROM game_favorites WHERE game_id = ? AND user_id = ?`,
		gameId, userId,
	).Scan(&f.GameId, &f.UserId, &f.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// RemoveFavorite unfavorites a game (not favorited also succeeds —
// idempotent).
func (m *AdminModel) RemoveFavorite(gameId string, userId int64) error {
	_, err := m.db.Exec(`DELETE FROM game_favorites WHERE game_id = ? AND user_id = ?`, gameId, userId)
	return err
}

// ListMyFavorites lists the user's own favorites (newest first).
func (m *AdminModel) ListMyFavorites(userId int64, limit int) ([]*GameFavorite, error) {
	rows, err := m.db.Query(
		`SELECT game_id, user_id, created_at FROM game_favorites WHERE user_id = ? ORDER BY created_at DESC, game_id ASC LIMIT ?`,
		userId, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*GameFavorite, 0, 8)
	for rows.Next() {
		var f GameFavorite
		if err := rows.Scan(&f.GameId, &f.UserId, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

// ListFavoriteUsersByGame lists the favorite audience (launch-notice
// recipients; dedup holds naturally).
func (m *AdminModel) ListFavoriteUsersByGame(gameId string, limit int) ([]int64, error) {
	rows, err := m.db.Query(
		`SELECT user_id FROM game_favorites WHERE game_id = ? ORDER BY user_id LIMIT ?`,
		gameId, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, 16)
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}
