package model

import (
	"database/sql"
	"fmt"

	"github.com/tappi/tappi/services/community/internal/types"
)

// DirectMessageStore repository interface for direct messages (same
// dual-driver setup as NotificationStore). Conversations are aggregated by
// peer (the other user): I take recipient for messages I sent and sender
// for messages I received; is_read flips only the recipient row, never the
// sender's copy.
// No secondary index: at local deployment scale a full-table scan suffices,
// and cross-dialect index syntax differences are not worth it (SQLite
// supports IF NOT EXISTS, MySQL does not); revisit at larger volume.
type DirectMessageStore interface {
	CreateDirectMessagesTable() error
	Send(msg *types.DirectMessage) error
	Conversations(userId int64) ([]*types.DMConversation, error)
	Thread(userId, peer, limit, offset int64) ([]*types.DirectMessage, int64, error)
	MarkPeerRead(userId, peer int64) (int64, error)
	CountUnread(userId int64) (int64, error)
}

type DirectMessageModel struct {
	db *sql.DB
}

// NewDirectMessageModel creates a direct message model (connection pool
// clamped to 1, shared with the other models)
func NewDirectMessageModel(db *sql.DB) *DirectMessageModel {
	db.SetMaxOpenConns(1)
	return &DirectMessageModel{db: db}
}

const dmColumns = `id, sender_id, recipient_id, content, is_read, created_at`

func (m *DirectMessageModel) CreateDirectMessagesTable() error {
	query := `
		CREATE TABLE IF NOT EXISTS direct_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			sender_id INTEGER NOT NULL,
			recipient_id INTEGER NOT NULL,
			content VARCHAR(2000) NOT NULL,
			is_read INTEGER NOT NULL DEFAULT 0,
			created_at VARCHAR(32) NOT NULL
		)
	`
	if _, err := m.db.Exec(query); err != nil {
		query = `
			CREATE TABLE IF NOT EXISTS direct_messages (
				id BIGINT AUTO_INCREMENT PRIMARY KEY,
				sender_id BIGINT NOT NULL,
				recipient_id BIGINT NOT NULL,
				content VARCHAR(2000) NOT NULL,
				is_read TINYINT NOT NULL DEFAULT 0,
				created_at VARCHAR(32) NOT NULL
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
		`
		if _, err := m.db.Exec(query); err != nil {
			return fmt.Errorf("failed to create direct_messages table (tried SQLite and MySQL formats): %w", err)
		}
	}
	return nil
}

// Send inserts a single direct message.
func (m *DirectMessageModel) Send(msg *types.DirectMessage) error {
	res, err := m.db.Exec(
		`INSERT INTO direct_messages (sender_id, recipient_id, content, is_read, created_at)
		 VALUES (?, ?, ?, 0, ?)`,
		msg.SenderId, msg.RecipientId, msg.Content, msg.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to write direct message: %w", err)
	}
	if id, err := res.LastInsertId(); err == nil {
		msg.Id = id
	}
	return nil
}

// Conversations lists conversations: aggregated by peer (last message +
// per-peer unread counts), ordered by most recent activity. A three-step
// assembly keeps SQLite/MySQL dialect compatibility.
func (m *DirectMessageModel) Conversations(userId int64) ([]*types.DMConversation, error) {
	// 1) last message id for each peer
	rows, err := m.db.Query(`
		SELECT peer, MAX(id) FROM (
			SELECT CASE WHEN sender_id = ? THEN recipient_id ELSE sender_id END AS peer, id
			FROM direct_messages WHERE sender_id = ? OR recipient_id = ?
		) GROUP BY peer ORDER BY MAX(id) DESC`, userId, userId, userId)
	if err != nil {
		return nil, fmt.Errorf("failed to query conversations: %w", err)
	}
	type peerLast struct {
		peer   int64
		lastId int64
	}
	peers := make([]peerLast, 0)
	for rows.Next() {
		var pl peerLast
		if err := rows.Scan(&pl.peer, &pl.lastId); err != nil {
			rows.Close()
			return nil, fmt.Errorf("failed to read conversation: %w", err)
		}
		peers = append(peers, pl)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate conversations: %w", err)
	}
	if len(peers) == 0 {
		return []*types.DMConversation{}, nil
	}

	// 2) content of the last message for each peer
	lastById := make(map[int64]*types.DirectMessage, len(peers))
	for _, pl := range peers {
		msg := &types.DirectMessage{}
		var isRead int64
		err := m.db.QueryRow(
			`SELECT `+dmColumns+` FROM direct_messages WHERE id = ?`, pl.lastId,
		).Scan(&msg.Id, &msg.SenderId, &msg.RecipientId, &msg.Content, &isRead, &msg.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("failed to query conversation last message: %w", err)
		}
		msg.IsRead = isRead != 0
		lastById[pl.peer] = msg
	}

	// 3) unread counts per peer (received by me, unread)
	unreadBy := make(map[int64]int64)
	if userId > 0 {
		rows, err := m.db.Query(
			`SELECT sender_id, COUNT(1) FROM direct_messages WHERE recipient_id = ? AND is_read = 0 GROUP BY sender_id`,
			userId,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to count conversation unread: %w", err)
		}
		for rows.Next() {
			var peer, n int64
			if err := rows.Scan(&peer, &n); err != nil {
				rows.Close()
				return nil, fmt.Errorf("failed to read conversation unread: %w", err)
			}
			unreadBy[peer] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("failed to iterate conversation unread: %w", err)
		}
	}

	list := make([]*types.DMConversation, 0, len(peers))
	for _, pl := range peers {
		msg := lastById[pl.peer]
		list = append(list, &types.DMConversation{
			PeerId:      pl.peer,
			LastMessage: msg.Content,
			LastAt:      msg.CreatedAt,
			Unread:      unreadBy[pl.peer],
		})
	}
	return list, nil
}

// Thread returns the messages exchanged with a peer, id descending (newest
// first) plus the full total.
func (m *DirectMessageModel) Thread(userId, peer, limit, offset int64) ([]*types.DirectMessage, int64, error) {
	pair := `(sender_id = ? AND recipient_id = ?) OR (sender_id = ? AND recipient_id = ?)`
	var total int64
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM direct_messages WHERE `+pair, userId, peer, peer, userId).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count direct messages: %w", err)
	}

	rows, err := m.db.Query(
		`SELECT `+dmColumns+` FROM direct_messages WHERE `+pair+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		userId, peer, peer, userId, limit, offset,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to query direct messages: %w", err)
	}
	defer rows.Close()

	list := make([]*types.DirectMessage, 0)
	for rows.Next() {
		msg := &types.DirectMessage{}
		var isRead int64
		if err := rows.Scan(&msg.Id, &msg.SenderId, &msg.RecipientId, &msg.Content, &isRead, &msg.CreatedAt); err != nil {
			return nil, 0, fmt.Errorf("failed to read direct message: %w", err)
		}
		msg.IsRead = isRead != 0
		list = append(list, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("failed to iterate direct messages: %w", err)
	}
	return list, total, nil
}

// MarkPeerRead marks the messages I received from a peer as read; returns
// the number of rows actually flipped (0 = no new messages, idempotent success).
func (m *DirectMessageModel) MarkPeerRead(userId, peer int64) (int64, error) {
	res, err := m.db.Exec(
		`UPDATE direct_messages SET is_read = 1 WHERE recipient_id = ? AND sender_id = ? AND is_read = 0`,
		userId, peer,
	)
	if err != nil {
		return 0, fmt.Errorf("failed to mark direct messages read: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to mark direct messages read: %w", err)
	}
	return n, nil
}

func (m *DirectMessageModel) CountUnread(userId int64) (int64, error) {
	var count int64
	if err := m.db.QueryRow(
		`SELECT COUNT(*) FROM direct_messages WHERE recipient_id = ? AND is_read = 0`, userId,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("failed to count unread direct messages: %w", err)
	}
	return count, nil
}
