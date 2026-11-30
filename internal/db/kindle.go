package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// This file holds the Send to Kindle storage of the kindle fork: each
// account's Send to Kindle address and the record of every attempt to email a
// book (kindle_deliveries), both from migration 141.

// SetKindleEmail stores or clears (nil) the account's Send to Kindle address.
// The caller validates the address; this only writes it.
func (r *UserRepo) SetKindleEmail(ctx context.Context, id int64, addr *string) error {
	var v any
	if addr != nil && strings.TrimSpace(*addr) != "" {
		v = strings.TrimSpace(*addr)
	}
	res, err := r.db.ExecContext(ctx,
		"UPDATE users SET kindle_email=?, updated_at=? WHERE id=?",
		v, time.Now().UTC(), id)
	if err != nil {
		return fmt.Errorf("set kindle email: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrUserNotFound
	}
	return nil
}

// Kindle delivery sources: what started an attempt.
const (
	KindleSourceImport = "import"
	KindleSourceManual = "manual"
	KindleSourceTest   = "test"
)

// Kindle delivery outcomes.
const (
	KindleStatusSent   = "sent"
	KindleStatusFailed = "failed"
)

// KindleDelivery is one attempt to email a book to an account's Kindle.
type KindleDelivery struct {
	ID        int64
	UserID    int64
	Username  string // joined in by List
	BookID    *int64
	BookTitle string
	Recipient string
	Path      string
	Source    string
	Status    string
	Error     string
	CreatedAt time.Time
}

// KindleDeliveryRepo stores kindle_deliveries rows.
type KindleDeliveryRepo struct {
	db *sql.DB
}

func NewKindleDeliveryRepo(db *sql.DB) *KindleDeliveryRepo { return &KindleDeliveryRepo{db: db} }

// Record writes one attempt.
func (r *KindleDeliveryRepo) Record(ctx context.Context, d *KindleDelivery) error {
	now := time.Now().UTC()
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO kindle_deliveries (user_id, book_id, book_title, recipient, path, source, status, error, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.UserID, d.BookID, d.BookTitle, d.Recipient, d.Path, d.Source, d.Status, d.Error, now)
	if err != nil {
		return fmt.Errorf("record kindle delivery: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	d.ID, d.CreatedAt = id, now
	return nil
}

// List returns the newest attempts first. userID 0 lists every account's.
func (r *KindleDeliveryRepo) List(ctx context.Context, userID int64, limit int) ([]KindleDelivery, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT d.id, d.user_id, COALESCE(u.username, ''), d.book_id, d.book_title, d.recipient, d.path,
		d.source, d.status, d.error, d.created_at
		FROM kindle_deliveries d LEFT JOIN users u ON u.id = d.user_id`
	var args []any
	if userID != 0 {
		q += " WHERE d.user_id = ?"
		args = append(args, userID)
	}
	q += " ORDER BY d.id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list kindle deliveries: %w", err)
	}
	defer rows.Close()
	out := []KindleDelivery{}
	for rows.Next() {
		var d KindleDelivery
		if err := rows.Scan(&d.ID, &d.UserID, &d.Username, &d.BookID, &d.BookTitle, &d.Recipient, &d.Path,
			&d.Source, &d.Status, &d.Error, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SentOnImport reports whether bookID already went to userID automatically.
// The import hook checks it so a re-import of the same book (a retried
// download, a second request for it) does not mail it twice. A manual send
// is always allowed and is not counted here.
func (r *KindleDeliveryRepo) SentOnImport(ctx context.Context, userID, bookID int64) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM kindle_deliveries WHERE user_id=? AND book_id=? AND source=? AND status=?`,
		userID, bookID, KindleSourceImport, KindleStatusSent).Scan(&n)
	return n > 0, err
}

// ApprovedBookRequesters returns the accounts whose book request for bookID
// was approved: the people waiting for that book. A book that was already in
// the library when someone asked for it keeps its first owner, so the owner
// alone does not name everyone who asked.
func (r *RequestRepo) ApprovedBookRequesters(ctx context.Context, bookID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT owner_user_id FROM requests
		 WHERE kind = 'book' AND status = 'approved' AND result_book_id = ?
		 ORDER BY owner_user_id`, bookID)
	if err != nil {
		return nil, fmt.Errorf("list book requesters: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
