package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Invite codes for the kindle fork's sign up page (migration 142).

// Invite is one invite code.
type Invite struct {
	Code           string
	Note           string
	CreatedBy      *int64
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedBy         *int64
	UsedByUsername string // joined in by List
	UsedAt         *time.Time
}

// Usable reports whether the code can still create an account at now.
func (i Invite) Usable(now time.Time) bool {
	return i.UsedBy == nil && i.UsedAt == nil && now.Before(i.ExpiresAt)
}

// Invite errors.
var (
	// ErrInviteInvalid covers an unknown, used and expired code alike, so an
	// answer never tells a guesser which codes exist.
	ErrInviteInvalid = errors.New("invite is not valid")
	ErrUsernameTaken = errors.New("username is taken")
)

// InviteRepo stores invite codes.
type InviteRepo struct {
	db *sql.DB
}

func NewInviteRepo(db *sql.DB) *InviteRepo { return &InviteRepo{db: db} }

// Create stores a new code.
func (r *InviteRepo) Create(ctx context.Context, code, note string, createdBy int64, expiresAt time.Time) (*Invite, error) {
	now := time.Now().UTC()
	var by any
	if createdBy != 0 {
		by = createdBy
	}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO invites (code, note, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		code, note, by, now, expiresAt.UTC()); err != nil {
		return nil, fmt.Errorf("create invite: %w", err)
	}
	inv := &Invite{Code: code, Note: note, CreatedAt: now, ExpiresAt: expiresAt.UTC()}
	if createdBy != 0 {
		inv.CreatedBy = &createdBy
	}
	return inv, nil
}

const inviteCols = `i.code, i.note, i.created_by, i.created_at, i.expires_at, i.used_by, COALESCE(u.username, ''), i.used_at`

func scanInvite(row interface{ Scan(...any) error }) (*Invite, error) {
	var i Invite
	if err := row.Scan(&i.Code, &i.Note, &i.CreatedBy, &i.CreatedAt, &i.ExpiresAt, &i.UsedBy, &i.UsedByUsername, &i.UsedAt); err != nil {
		return nil, err
	}
	return &i, nil
}

// List returns every code, newest first.
func (r *InviteRepo) List(ctx context.Context) ([]Invite, error) {
	rows, err := r.db.QueryContext(ctx,
		"SELECT "+inviteCols+" FROM invites i LEFT JOIN users u ON u.id = i.used_by ORDER BY i.created_at DESC, i.code")
	if err != nil {
		return nil, fmt.Errorf("list invites: %w", err)
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		i, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	return out, rows.Err()
}

// Get returns the code, or nil when there is none.
func (r *InviteRepo) Get(ctx context.Context, code string) (*Invite, error) {
	i, err := scanInvite(r.db.QueryRowContext(ctx,
		"SELECT "+inviteCols+" FROM invites i LEFT JOIN users u ON u.id = i.used_by WHERE i.code = ?", code))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get invite: %w", err)
	}
	return i, nil
}

// Delete removes a code, used or not. It answers ErrInviteInvalid when there
// is no such code.
func (r *InviteRepo) Delete(ctx context.Context, code string) error {
	res, err := r.db.ExecContext(ctx, "DELETE FROM invites WHERE code = ?", code)
	if err != nil {
		return fmt.Errorf("delete invite: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrInviteInvalid
	}
	return nil
}

// InviteSignup is what a person fills in on the join page.
type InviteSignup struct {
	Code         string
	Username     string
	PasswordHash string
	Role         string
	KindleEmail  string
	// AutoApprove is stored as the account's own setting, so the account
	// keeps approving its own requests whatever the system default is.
	AutoApprove bool
}

// Redeem creates the account and spends the code in one transaction: the code
// must exist, be unused and unexpired, and the username must be free. Two
// people racing for one code cannot both get an account, because the spend is
// conditional on used_by still being NULL and the transaction rolls back
// otherwise.
func (r *InviteRepo) Redeem(ctx context.Context, s InviteSignup, now time.Time) (*User, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("redeem invite: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var expires time.Time
	err = tx.QueryRowContext(ctx,
		"SELECT expires_at FROM invites WHERE code = ? AND used_by IS NULL AND used_at IS NULL", s.Code).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInviteInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("redeem invite: %w", err)
	}
	if !now.Before(expires) {
		return nil, ErrInviteInvalid
	}

	var taken int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE username = ?", s.Username).Scan(&taken); err != nil {
		return nil, fmt.Errorf("redeem invite: %w", err)
	}
	if taken > 0 {
		return nil, ErrUsernameTaken
	}

	ts := now.UTC()
	var kindle any
	if s.KindleEmail != "" {
		kindle = s.KindleEmail
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, role, created_at, updated_at, requests_auto_approve_override, kindle_email)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		s.Username, s.PasswordHash, s.Role, ts, ts, boolToInt(s.AutoApprove), kindle)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("redeem invite: create user: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	spent, err := tx.ExecContext(ctx,
		"UPDATE invites SET used_by = ?, used_at = ? WHERE code = ? AND used_by IS NULL AND used_at IS NULL",
		id, ts, s.Code)
	if err != nil {
		return nil, fmt.Errorf("redeem invite: spend code: %w", err)
	}
	if n, err := spent.RowsAffected(); err != nil {
		return nil, err
	} else if n != 1 {
		return nil, ErrInviteInvalid
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("redeem invite: %w", err)
	}
	u := &User{
		ID: id, Username: s.Username, PasswordHash: s.PasswordHash, Role: s.Role,
		CreatedAt: ts, UpdatedAt: ts, SessionEpoch: 1,
	}
	aa := s.AutoApprove
	u.RequestsAutoApprove = &aa
	if s.KindleEmail != "" {
		k := s.KindleEmail
		u.KindleEmail = &k
	}
	return u, nil
}
