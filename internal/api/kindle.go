package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/vavallee/bindery/internal/auth"
	"github.com/vavallee/bindery/internal/db"
	"github.com/vavallee/bindery/internal/kindle"
	"github.com/vavallee/bindery/internal/models"
)

// Settings keys for the outgoing mail account Send to Kindle uses (kindle
// fork, K1). The password is a secret: it is written only through
// PUT /kindle/mail and never read back over the API.
const (
	SettingMailSMTPHost     = "mail.smtp_host"
	SettingMailSMTPPort     = "mail.smtp_port"
	SettingMailSMTPUser     = "mail.smtp_user"
	SettingMailSMTPPassword = "mail.smtp_password" //nolint:gosec // #nosec G101 -- settings key name, not a credential value
	SettingMailFrom         = "mail.from"
)

// Defaults for a Gmail account, which is what this fork is set up for.
const (
	defaultMailHost = "smtp.gmail.com"
	defaultMailPort = 587
)

// LoadMailConfig reads the mail account from settings, with the Gmail
// defaults for host and port.
func LoadMailConfig(settings *db.SettingsRepo) kindle.Config {
	ctx := context.Background()
	get := func(key string) string {
		if settings == nil {
			return ""
		}
		s, _ := settings.Get(ctx, key)
		if s == nil {
			return ""
		}
		return strings.TrimSpace(s.Value)
	}
	cfg := kindle.Config{
		Host:     get(SettingMailSMTPHost),
		Username: get(SettingMailSMTPUser),
		From:     get(SettingMailFrom),
		Port:     defaultMailPort,
	}
	if settings != nil {
		if s, _ := settings.Get(ctx, SettingMailSMTPPassword); s != nil {
			// Not trimmed: a password may end in a space. Gmail app
			// passwords are shown with spaces between groups, which Gmail
			// ignores, so those are removed.
			cfg.Password = s.Value
			if len(strings.ReplaceAll(cfg.Password, " ", "")) == 16 {
				cfg.Password = strings.ReplaceAll(cfg.Password, " ", "")
			}
		}
	}
	if cfg.Host == "" {
		cfg.Host = defaultMailHost
	}
	if p, err := strconv.Atoi(get(SettingMailSMTPPort)); err == nil && p > 0 && p <= 65535 {
		cfg.Port = p
	}
	if cfg.From == "" {
		cfg.From = cfg.Username
	}
	return cfg
}

// KindleHandler serves the Send to Kindle endpoints.
//
//	GET  /kindle/mail                  admin: the mail account, password redacted
//	PUT  /kindle/mail                  admin: save it
//	POST /kindle/mail/test             admin: send a test document
//	GET  /kindle/deliveries            admin: every account's recent sends
//	PUT  /auth/users/{id}/kindle       admin: set any account's address
//	GET  /auth/me/kindle               any account: own address and sends
//	PUT  /auth/me/kindle               any account: set own address
//	POST /requests/library/{id}/send   any account: send a library book to self
type KindleHandler struct {
	settings   *db.SettingsRepo
	users      *db.UserRepo
	books      *db.BookRepo
	deliveries *db.KindleDeliveryRepo
	svc        *kindle.Service
}

func NewKindleHandler(settings *db.SettingsRepo, users *db.UserRepo, books *db.BookRepo, deliveries *db.KindleDeliveryRepo, svc *kindle.Service) *KindleHandler {
	return &KindleHandler{settings: settings, users: users, books: books, deliveries: deliveries, svc: svc}
}

type mailConfigResponse struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	From               string `json:"from"`
	PasswordConfigured bool   `json:"passwordConfigured"`
	Ready              bool   `json:"ready"`
	NotReadyReason     string `json:"notReadyReason,omitempty"`
}

func (h *KindleHandler) mailResponse() mailConfigResponse {
	cfg := LoadMailConfig(h.settings)
	ok, why := cfg.Ready()
	return mailConfigResponse{
		Host: cfg.Host, Port: cfg.Port, Username: cfg.Username, From: cfg.From,
		PasswordConfigured: cfg.Password != "", Ready: ok, NotReadyReason: why,
	}
}

// GetMailConfig answers GET /kindle/mail.
func (h *KindleHandler) GetMailConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.mailResponse())
}

type mailConfigRequest struct {
	Host     *string `json:"host"`
	Port     *int    `json:"port"`
	Username *string `json:"username"`
	Password *string `json:"password"`
	From     *string `json:"from"`
}

// SetMailConfig answers PUT /kindle/mail. Every field is optional; an empty
// or absent password leaves the stored one alone.
func (h *KindleHandler) SetMailConfig(w http.ResponseWriter, r *http.Request) {
	var req mailConfigRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var kvs []db.SettingKV
	if req.Host != nil {
		host := strings.TrimSpace(*req.Host)
		if host == "" || strings.ContainsAny(host, " /:\r\n\t") || len(host) > 253 {
			writeErr(w, http.StatusBadRequest, "the SMTP host should be a host name such as smtp.gmail.com")
			return
		}
		kvs = append(kvs, db.SettingKV{Key: SettingMailSMTPHost, Value: host})
	}
	if req.Port != nil {
		if *req.Port <= 0 || *req.Port > 65535 {
			writeErr(w, http.StatusBadRequest, "the SMTP port should be between 1 and 65535 (Gmail uses 587)")
			return
		}
		kvs = append(kvs, db.SettingKV{Key: SettingMailSMTPPort, Value: strconv.Itoa(*req.Port)})
	}
	if req.Username != nil {
		u := strings.TrimSpace(*req.Username)
		if strings.ContainsAny(u, "\r\n") {
			writeErr(w, http.StatusBadRequest, "invalid SMTP username")
			return
		}
		kvs = append(kvs, db.SettingKV{Key: SettingMailSMTPUser, Value: u})
	}
	if req.From != nil {
		from := strings.TrimSpace(*req.From)
		if from != "" {
			norm, err := kindle.NormalizeAddress(from)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "the sender should be one email address, such as you@gmail.com")
				return
			}
			from = norm
		}
		kvs = append(kvs, db.SettingKV{Key: SettingMailFrom, Value: from})
	}
	if req.Password != nil && *req.Password != "" {
		if strings.ContainsAny(*req.Password, "\r\n") {
			writeErr(w, http.StatusBadRequest, "invalid SMTP password")
			return
		}
		kvs = append(kvs, db.SettingKV{Key: SettingMailSMTPPassword, Value: *req.Password})
	}
	if len(kvs) > 0 {
		if err := h.settings.SetMany(r.Context(), kvs); err != nil {
			writeServerError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, h.mailResponse())
}

// TestMail answers POST /kindle/mail/test with {"to": "..."}; without "to" it
// sends to the caller's own Kindle address.
func (h *KindleHandler) TestMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		To string `json:"to"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	ctx := r.Context()
	uid := auth.UserIDFromContext(ctx)
	to := strings.TrimSpace(req.To)
	if to == "" && uid != 0 {
		if u, err := h.users.GetByID(ctx, uid); err == nil && u != nil && u.KindleEmail != nil {
			to = *u.KindleEmail
		}
	}
	if to == "" {
		writeErr(w, http.StatusBadRequest, "set your own Kindle address first, or give an address to send the test to")
		return
	}
	addr, err := kindle.NormalizeAddress(to)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "that is not a valid email address")
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := h.svc.SendTest(tctx, uid, addr); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Test sent to " + addr + ". It should appear on the Kindle within a few minutes."})
}

type kindleDeliveryResponse struct {
	ID        int64  `json:"id"`
	Username  string `json:"username,omitempty"`
	BookID    *int64 `json:"bookId,omitempty"`
	BookTitle string `json:"bookTitle"`
	Recipient string `json:"recipient"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	CreatedAt string `json:"createdAt"`
}

func toDeliveryResponses(ds []db.KindleDelivery, withUser bool) []kindleDeliveryResponse {
	out := make([]kindleDeliveryResponse, 0, len(ds))
	for _, d := range ds {
		r := kindleDeliveryResponse{
			ID: d.ID, BookID: d.BookID, BookTitle: d.BookTitle, Recipient: d.Recipient,
			Source: d.Source, Status: d.Status, Error: d.Error,
			CreatedAt: d.CreatedAt.UTC().Format(time.RFC3339),
		}
		if withUser {
			r.Username = d.Username
		}
		out = append(out, r)
	}
	return out
}

// ListDeliveries answers GET /kindle/deliveries (admin).
func (h *KindleHandler) ListDeliveries(w http.ResponseWriter, r *http.Request) {
	ds, err := h.deliveries.List(r.Context(), 0, 200)
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toDeliveryResponses(ds, true))
}

// GetMyKindle answers GET /auth/me/kindle: the caller's address, the address
// books come from (which the reader must approve at Amazon) and their recent
// sends.
func (h *KindleHandler) GetMyKindle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserIDFromContext(ctx)
	if uid == 0 {
		writeErr(w, http.StatusBadRequest, "sign in to an account to see its Kindle settings")
		return
	}
	u, err := h.users.GetByID(ctx, uid)
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	if u == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	ds, err := h.deliveries.List(ctx, uid, 25)
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	cfg := LoadMailConfig(h.settings)
	ready, _ := cfg.Ready()
	writeJSON(w, http.StatusOK, map[string]any{
		"kindleEmail": u.KindleEmail,
		"senderEmail": cfg.From,
		"mailReady":   ready,
		"deliveries":  toDeliveryResponses(ds, false),
	})
}

// SetMyKindle answers PUT /auth/me/kindle {"kindleEmail": "..."}. An empty
// value clears it. Only an admin may give an address outside Amazon's
// Send to Kindle domains: anyone else could otherwise use the install's mail
// account to send files to any address.
func (h *KindleHandler) SetMyKindle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserIDFromContext(ctx)
	if uid == 0 {
		writeErr(w, http.StatusBadRequest, "sign in to an account to set its Kindle address")
		return
	}
	addr, ok := h.decodeAddress(w, r, auth.UserRoleFromContext(ctx) == auth.RoleAdmin)
	if !ok {
		return
	}
	if err := h.users.SetKindleEmail(ctx, uid, addr); err != nil {
		writeServerError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"kindleEmail": addr})
}

// SetUserKindle answers PUT /auth/users/{id}/kindle (admin). The admin may set
// any address; a warning comes back when it is not a Kindle one.
func (h *KindleHandler) SetUserKindle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	addr, ok := h.decodeAddress(w, r, true)
	if !ok {
		return
	}
	if err := h.users.SetKindleEmail(r.Context(), id, addr); err != nil {
		if errors.Is(err, db.ErrUserNotFound) {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		writeServerError(w, r, err)
		return
	}
	resp := map[string]any{"kindleEmail": addr}
	if addr != nil && !kindle.IsKindleAddress(*addr) {
		resp["warning"] = "This is not a Send to Kindle address, so books will arrive as ordinary email attachments."
	}
	writeJSON(w, http.StatusOK, resp)
}

// decodeAddress reads {"kindleEmail": "..."}. nil means clear.
func (h *KindleHandler) decodeAddress(w http.ResponseWriter, r *http.Request, allowAny bool) (*string, bool) {
	var req struct {
		KindleEmail string `json:"kindleEmail"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return nil, false
	}
	if strings.TrimSpace(req.KindleEmail) == "" {
		return nil, true
	}
	var addr string
	var err error
	if allowAny {
		addr, err = kindle.NormalizeAddress(req.KindleEmail)
	} else {
		addr, err = kindle.NormalizeKindleAddress(req.KindleEmail)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, kindleAddressError(err))
		return nil, false
	}
	return &addr, true
}

func kindleAddressError(err error) string {
	if errors.Is(err, kindle.ErrNotKindle) {
		return "That is not a Send to Kindle address. It should end in @kindle.com; you can find it on Amazon under Manage Your Content and Devices, Preferences, Personal Document Settings."
	}
	return "That is not a valid email address."
}

// SendLibraryBook answers POST /requests/library/{id}/send: email a book the
// library already has to the caller's own Kindle. 202 when queued.
func (h *KindleHandler) SendLibraryBook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := auth.UserIDFromContext(ctx)
	if uid == 0 {
		writeErr(w, http.StatusBadRequest, "sign in to an account to send books to its Kindle")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	book, err := h.books.GetByID(ctx, id)
	if err != nil {
		writeServerError(w, r, err)
		return
	}
	if book == nil || !bookVisibleTo(ctx, book) {
		writeErr(w, http.StatusNotFound, "book not found")
		return
	}
	to, err := h.svc.SendBook(ctx, uid, book)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "to": to,
			"message": "On its way to " + to + ". It should appear on your Kindle within a few minutes."})
	case errors.Is(err, kindle.ErrNoAddress):
		writeErr(w, http.StatusBadRequest, "Add your Kindle address first (My Kindle).")
	case errors.Is(err, kindle.ErrNotConfigured):
		writeErr(w, http.StatusServiceUnavailable, "Sending to Kindle is not set up yet. Ask the admin.")
	case errors.Is(err, kindle.ErrNoFile), errors.Is(err, kindle.ErrTooLarge):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeServerError(w, r, err)
	}
}

// bookVisibleTo applies the library projection's scope: with tenancy off the
// whole library, otherwise the caller's own books and unowned ones.
func bookVisibleTo(ctx context.Context, b *models.Book) bool {
	if !auth.EnforceTenancy() || auth.UserRoleFromContext(ctx) == auth.RoleAdmin {
		return true
	}
	return b.OwnerUserID == 0 || b.OwnerUserID == auth.UserIDFromContext(ctx)
}

// kindleSendable is what the request create path asks when it answers "this
// book is already in the library": can the caller have it sent instead?
type kindleSendable interface {
	Sendable(ctx context.Context, bookID int64) bool
}

// WithKindle lets the request handler offer Send to my Kindle on a 409.
func (h *RequestHandler) WithKindle(k kindleSendable) *RequestHandler {
	h.kindle = k
	return h
}

// writeAlreadyInLibrary answers the 409 for a book that is already in the
// library. When the book has a file that can be emailed, the body carries
// sendable and bookId so the request page can offer Send to my Kindle.
func (h *RequestHandler) writeAlreadyInLibrary(ctx context.Context, w http.ResponseWriter, kind, foreignID, msg string) {
	body := map[string]any{"error": msg}
	if kind == models.RequestKindBook && h.kindle != nil {
		if b, err := h.books.GetByForeignID(ctx, foreignID); err == nil && b != nil && bookVisibleTo(ctx, b) && h.kindle.Sendable(ctx, b.ID) {
			body["sendable"] = true
			body["bookId"] = b.ID
		}
	}
	writeJSON(w, http.StatusConflict, body)
}

// LogKindleSetup notes once at startup whether mail is ready.
func LogKindleSetup(settings *db.SettingsRepo) {
	if ok, why := LoadMailConfig(settings).Ready(); !ok {
		slog.Info("kindle: sending is not set up yet", "reason", why)
	} else {
		slog.Info("kindle: sending is set up")
	}
}
