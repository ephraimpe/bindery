package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/vavallee/bindery/internal/auth"
	"github.com/vavallee/bindery/internal/db"
	"github.com/vavallee/bindery/internal/kindle"
)

// Invite links (kindle fork, K4).
//
//	GET    /invites              admin: list codes
//	POST   /invites              admin: new code {note, days}
//	DELETE /invites/{code}       admin: revoke a code
//	GET    /auth/invite/{code}   public: is the code usable?
//	POST   /auth/join            public: create a requester with a code
//
// The two public routes are in auth.AllowUnauthPath. Both spend the login
// rate limiter's per address budget on every code that does not work, so a
// code cannot be guessed, and join verifies nothing before that check.

const (
	inviteDefaultDays = 7
	inviteMaxDays     = 30
)

// joinUsernameRe is the username rule for accounts made from an invite:
// lower case letters, digits, '-' and '_', 3 to 32 characters, starting with
// a letter or digit.
var joinUsernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,31}$`)

// inviteCodeRe matches the codes NewInviteCode makes; anything else is
// refused before the database is asked.
var inviteCodeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16}$`)

// NewInviteCode returns 16 random URL safe characters (96 bits).
func NewInviteCode() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// InviteHandler serves the invite routes. Join signs the new account in with
// the auth handler's session cookie and spends its login limiter.
type InviteHandler struct {
	invites  *db.InviteRepo
	users    *db.UserRepo
	settings *db.SettingsRepo
	authH    *AuthHandler
	now      func() time.Time
}

func NewInviteHandler(invites *db.InviteRepo, users *db.UserRepo, settings *db.SettingsRepo, authH *AuthHandler) *InviteHandler {
	return &InviteHandler{invites: invites, users: users, settings: settings, authH: authH, now: time.Now}
}

type inviteResponse struct {
	Code      string  `json:"code"`
	Note      string  `json:"note"`
	CreatedAt string  `json:"createdAt"`
	ExpiresAt string  `json:"expiresAt"`
	Status    string  `json:"status"` // active, used, expired
	UsedBy    string  `json:"usedBy,omitempty"`
	UsedAt    *string `json:"usedAt,omitempty"`
}

func (h *InviteHandler) toResponse(i db.Invite) inviteResponse {
	r := inviteResponse{
		Code: i.Code, Note: i.Note,
		CreatedAt: i.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt: i.ExpiresAt.UTC().Format(time.RFC3339),
		UsedBy:    i.UsedByUsername,
	}
	switch {
	case i.UsedBy != nil || i.UsedAt != nil:
		r.Status = "used"
	case !h.now().Before(i.ExpiresAt):
		r.Status = "expired"
	default:
		r.Status = "active"
	}
	if i.UsedAt != nil {
		s := i.UsedAt.UTC().Format(time.RFC3339)
		r.UsedAt = &s
	}
	return r
}

// ListInvites answers GET /invites.
func (h *InviteHandler) ListInvites(w http.ResponseWriter, r *http.Request) {
	list, err := h.invites.List(r.Context())
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	out := make([]inviteResponse, 0, len(list))
	for _, i := range list {
		out = append(out, h.toResponse(i))
	}
	writeJSON(w, http.StatusOK, out)
}

// CreateInvite answers POST /invites {note, days}.
func (h *InviteHandler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note string `json:"note"`
		Days int    `json:"days"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	days := req.Days
	if days == 0 {
		days = inviteDefaultDays
	}
	if days < 1 || days > inviteMaxDays {
		writeErr(w, http.StatusBadRequest, "an invite lasts between 1 and 30 days")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len(note) > 200 {
		note = note[:200]
	}
	code, err := NewInviteCode()
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	inv, err := h.invites.Create(r.Context(), code, note, auth.UserIDFromContext(r.Context()), h.now().Add(time.Duration(days)*24*time.Hour))
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.toResponse(*inv))
}

// RevokeInvite answers DELETE /invites/{code}.
func (h *InviteHandler) RevokeInvite(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	if !inviteCodeRe.MatchString(code) {
		writeErr(w, http.StatusNotFound, "invite not found")
		return
	}
	if err := h.invites.Delete(r.Context(), code); err != nil {
		if errors.Is(err, db.ErrInviteInvalid) {
			writeErr(w, http.StatusNotFound, "invite not found")
			return
		}
		writeServerError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

const inviteInvalidMsg = "This invite link is not valid. It may have been used already or expired; ask for a new one."

// inviteLimiterKey keys the per address budget for invite codes apart from
// password guesses, so failed codes and failed logins do not share a count.
func inviteLimiterKey(r *http.Request) string { return "invite:" + clientIP(r) }

// CheckInvite answers GET /auth/invite/{code}: 200 {valid, senderEmail} for a
// usable code, 404 otherwise. A wrong code counts against the address.
func (h *InviteHandler) CheckInvite(w http.ResponseWriter, r *http.Request) {
	key := inviteLimiterKey(r)
	lim := h.authH.limiter
	if !lim.Allow(key) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts — try again later")
		return
	}
	code := chi.URLParam(r, "code")
	var inv *db.Invite
	if inviteCodeRe.MatchString(code) {
		var err error
		inv, err = h.invites.Get(r.Context(), code)
		if err != nil {
			writeServerError(w, r, err)
			return
		}
	}
	if inv == nil || !inv.Usable(h.now()) {
		lim.Record(key)
		writeErr(w, http.StatusNotFound, inviteInvalidMsg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":       true,
		"senderEmail": LoadMailConfig(h.settings).From,
		"expiresAt":   inv.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

type joinRequest struct {
	Code        string `json:"code"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	KindleEmail string `json:"kindleEmail"`
}

// Join answers POST /auth/join: create a requester whose requests approve
// themselves, store its Kindle address, spend the code and sign the person
// in. The whole create is one transaction (db.InviteRepo.Redeem).
func (h *InviteHandler) Join(w http.ResponseWriter, r *http.Request) {
	// Like /auth/setup this has no session to carry a CSRF token, so the
	// JSON content type is what keeps a cross-site form out.
	if !isJSONContentType(r.Header.Get("Content-Type")) {
		writeErr(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}
	if !h.authH.localAuthEnabled {
		writeErr(w, http.StatusForbidden, "local accounts are disabled")
		return
	}
	key := inviteLimiterKey(r)
	lim := h.authH.limiter
	if !lim.Allow(key) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts — try again later")
		return
	}
	var req joinRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ctx := r.Context()
	if !inviteCodeRe.MatchString(req.Code) {
		lim.Record(key)
		writeErr(w, http.StatusNotFound, inviteInvalidMsg)
		return
	}
	username := strings.TrimSpace(req.Username)
	if !joinUsernameRe.MatchString(username) {
		writeErr(w, http.StatusBadRequest, "Choose a username of 3 to 32 lower case letters, numbers, - or _, starting with a letter or number.")
		return
	}
	if msg := validatePassword(req.Password); msg != "" {
		writeErr(w, http.StatusBadRequest, "The password must be at least 8 characters.")
		return
	}
	addr, err := kindle.NormalizeKindleAddress(req.KindleEmail)
	if err != nil {
		writeErr(w, http.StatusBadRequest, kindleAddressError(err))
		return
	}
	// Check the code before paying for the password hash, so a guesser
	// cannot make the server run the KDF for free.
	inv, err := h.invites.Get(ctx, req.Code)
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	if inv == nil || !inv.Usable(h.now()) {
		lim.Record(key)
		writeErr(w, http.StatusNotFound, inviteInvalidMsg)
		return
	}
	hash, err := auth.HashPasswordContext(ctx, req.Password)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "server busy, try again")
		return
	}
	u, err := h.invites.Redeem(ctx, db.InviteSignup{
		Code: req.Code, Username: username, PasswordHash: hash,
		Role: auth.RoleRequester, KindleEmail: addr, AutoApprove: true,
	}, h.now())
	switch {
	case errors.Is(err, db.ErrUsernameTaken):
		writeErr(w, http.StatusConflict, "That username is taken. Choose another.")
		return
	case errors.Is(err, db.ErrInviteInvalid):
		lim.Record(key)
		writeErr(w, http.StatusNotFound, inviteInvalidMsg)
		return
	case err != nil:
		writeServerError(w, r, err)
		return
	}
	lim.Reset(key)
	slog.Info("invite: account created", "username", u.Username)
	if !h.authH.issueSession(w, r, ctx, u.ID, true) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": u.Username})
}
