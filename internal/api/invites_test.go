package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/vavallee/bindery/internal/auth"
	"github.com/vavallee/bindery/internal/db"
)

type inviteFixture struct {
	h        *InviteHandler
	k        *KindleHandler
	users    *db.UserRepo
	invites  *db.InviteRepo
	settings *db.SettingsRepo
	admin    *db.User
	router   chi.Router
}

func newInviteFixture(t *testing.T) *inviteFixture {
	t.Helper()
	database, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	ctx := context.Background()
	users := db.NewUserRepo(database)
	settings := db.NewSettingsRepo(database)
	if err := settings.Set(ctx, SettingAuthSessionSecret, "test-secret-32-bytes-long-enough"); err != nil { // gitleaks:allow
		t.Fatal(err)
	}
	admin, err := users.CreateFirstAdmin(ctx, "admin", "h")
	if err != nil {
		t.Fatal(err)
	}
	authH := NewAuthHandler(users, settings, auth.NewLoginLimiter(5, 15*time.Minute))
	invites := db.NewInviteRepo(database)
	f := &inviteFixture{
		h:     NewInviteHandler(invites, users, settings, authH),
		k:     NewKindleHandler(settings, users, db.NewBookRepo(database), db.NewKindleDeliveryRepo(database), nil),
		users: users, invites: invites, settings: settings, admin: admin,
	}
	r := chi.NewRouter()
	r.Get("/api/v1/auth/invite/{code}", f.h.CheckInvite)
	r.Post("/api/v1/auth/join", f.h.Join)
	r.Get("/api/v1/invites", f.h.ListInvites)
	r.Post("/api/v1/invites", f.h.CreateInvite)
	r.Delete("/api/v1/invites/{code}", f.h.RevokeInvite)
	r.Put("/api/v1/auth/me/kindle", f.k.SetMyKindle)
	r.Put("/api/v1/auth/users/{id}/kindle", f.k.SetUserKindle)
	r.Get("/api/v1/kindle/mail", f.k.GetMailConfig)
	r.Put("/api/v1/kindle/mail", f.k.SetMailConfig)
	f.router = r
	return f
}

func (f *inviteFixture) do(method, path, body string, as *db.User) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "100.64.0.9:5555"
	if as != nil {
		req = req.WithContext(auth.WithUserRole(auth.WithUserID(req.Context(), as.ID), as.Role))
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *inviteFixture) newCode(t *testing.T) string {
	t.Helper()
	rec := f.do(http.MethodPost, "/api/v1/invites", `{"note":"alice"}`, f.admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invite: %d %s", rec.Code, rec.Body)
	}
	var inv inviteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &inv); err != nil {
		t.Fatal(err)
	}
	if !inviteCodeRe.MatchString(inv.Code) || inv.Status != "active" {
		t.Fatalf("invite %+v", inv)
	}
	return inv.Code
}

func TestJoinCreatesAutoApprovedRequesterAndSignsIn(t *testing.T) {
	f := newInviteFixture(t)
	code := f.newCode(t)

	if rec := f.do(http.MethodGet, "/api/v1/auth/invite/"+code, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("check: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(http.MethodPost, "/api/v1/auth/join",
		`{"code":"`+code+`","username":"alice","password":"correct horse","kindleEmail":"Alice_1@Kindle.com"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("join: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), auth.SessionCookieName+"=") {
		t.Fatal("join did not sign the new account in")
	}
	u, _ := f.users.GetByUsername(context.Background(), "alice")
	if u == nil || u.Role != auth.RoleRequester || u.RequestsAutoApprove == nil || !*u.RequestsAutoApprove ||
		u.KindleEmail == nil || *u.KindleEmail != "Alice_1@kindle.com" {
		t.Fatalf("account %+v", u)
	}

	// The same link does not work twice.
	if rec := f.do(http.MethodGet, "/api/v1/auth/invite/"+code, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("check after use: %d", rec.Code)
	}
	rec = f.do(http.MethodPost, "/api/v1/auth/join",
		`{"code":"`+code+`","username":"mallory","password":"correct horse","kindleEmail":"m@kindle.com"}`, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("reuse: %d %s", rec.Code, rec.Body)
	}
}

func TestJoinValidation(t *testing.T) {
	f := newInviteFixture(t)
	code := f.newCode(t)
	cases := []struct {
		body string
		want int
	}{
		{`{"code":"` + code + `","username":"Alice","password":"correct horse","kindleEmail":"a@kindle.com"}`, http.StatusBadRequest},
		{`{"code":"` + code + `","username":"al","password":"correct horse","kindleEmail":"a@kindle.com"}`, http.StatusBadRequest},
		{`{"code":"` + code + `","username":"alice","password":"short","kindleEmail":"a@kindle.com"}`, http.StatusBadRequest},
		{`{"code":"` + code + `","username":"alice","password":"correct horse","kindleEmail":"a@gmail.com"}`, http.StatusBadRequest},
		{`{"code":"` + code + `","username":"admin","password":"correct horse","kindleEmail":"a@kindle.com"}`, http.StatusConflict},
	}
	for _, c := range cases {
		if rec := f.do(http.MethodPost, "/api/v1/auth/join", c.body, nil); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.body, rec.Code, rec.Body, c.want)
		}
	}
	// None of those spent the code.
	if inv, _ := f.invites.Get(context.Background(), code); !inv.Usable(time.Now()) {
		t.Fatal("a refused join spent the code")
	}
	// A form post (no JSON content type) is refused.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/join", strings.NewReader("code=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("form post: %d", rec.Code)
	}
}

func TestInviteGuessingIsRateLimited(t *testing.T) {
	f := newInviteFixture(t)
	code := f.newCode(t)
	for i := 0; i < 5; i++ {
		if rec := f.do(http.MethodGet, "/api/v1/auth/invite/ZZZZZZZZZZZZZZZZ", "", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("guess %d: %d", i, rec.Code)
		}
	}
	// Even the right code is refused from that address now.
	if rec := f.do(http.MethodGet, "/api/v1/auth/invite/"+code, "", nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after 5 bad codes: %d, want 429", rec.Code)
	}
	rec := f.do(http.MethodPost, "/api/v1/auth/join",
		`{"code":"`+code+`","username":"alice","password":"correct horse","kindleEmail":"a@kindle.com"}`, nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("join after 5 bad codes: %d, want 429", rec.Code)
	}
}

func TestExpiredAndRevokedInvites(t *testing.T) {
	f := newInviteFixture(t)
	code := f.newCode(t)
	f.h.now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if rec := f.do(http.MethodGet, "/api/v1/auth/invite/"+code, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expired check: %d", rec.Code)
	}
	f.h.now = time.Now
	if rec := f.do(http.MethodDelete, "/api/v1/invites/"+code, "", f.admin); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d", rec.Code)
	}
	if rec := f.do(http.MethodGet, "/api/v1/auth/invite/"+code, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("revoked check: %d", rec.Code)
	}
	if rec := f.do(http.MethodPost, "/api/v1/invites", `{"days":31}`, f.admin); rec.Code != http.StatusBadRequest {
		t.Fatalf("31 days: %d", rec.Code)
	}
}

func TestSetKindleAddressRules(t *testing.T) {
	f := newInviteFixture(t)
	ctx := context.Background()
	alice, _ := f.users.Create(ctx, "alice", "h")
	_ = f.users.SetRole(ctx, alice.ID, auth.RoleRequester)
	alice.Role = auth.RoleRequester

	if rec := f.do(http.MethodPut, "/api/v1/auth/me/kindle", `{"kindleEmail":"alice@gmail.com"}`, alice); rec.Code != http.StatusBadRequest {
		t.Fatalf("requester non-Kindle address: %d", rec.Code)
	}
	if rec := f.do(http.MethodPut, "/api/v1/auth/me/kindle", `{"kindleEmail":"alice@kindle.com"}`, alice); rec.Code != http.StatusOK {
		t.Fatalf("requester Kindle address: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodPut, "/api/v1/auth/me/kindle", `{"kindleEmail":"a@kindle.com\r\nBcc: x@y.com"}`, alice); rec.Code != http.StatusBadRequest {
		t.Fatalf("header injection: %d", rec.Code)
	}
	// The admin may set any address, with a warning.
	rec := f.do(http.MethodPut, "/api/v1/auth/users/"+itoa(alice.ID)+"/kindle", `{"kindleEmail":"alice@gmail.com"}`, f.admin)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "warning") {
		t.Fatalf("admin override: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodPut, "/api/v1/auth/me/kindle", `{"kindleEmail":""}`, alice); rec.Code != http.StatusOK {
		t.Fatalf("clear: %d", rec.Code)
	}
	if u, _ := f.users.GetByID(ctx, alice.ID); u.KindleEmail != nil {
		t.Fatal("address not cleared")
	}
}

func TestMailConfigNeverReturnsPassword(t *testing.T) {
	f := newInviteFixture(t)
	rec := f.do(http.MethodPut, "/api/v1/kindle/mail",
		`{"username":"books@gmail.com","password":"abcd efgh ijkl mnop","from":"books@gmail.com"}`, f.admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "abcd") {
		t.Fatal("password echoed back")
	}
	var got mailConfigResponse
	rec = f.do(http.MethodGet, "/api/v1/kindle/mail", "", f.admin)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.PasswordConfigured || !got.Ready || got.Host != "smtp.gmail.com" || got.Port != 587 || strings.Contains(rec.Body.String(), "abcd") {
		t.Fatalf("config %+v", got)
	}
	if cfg := LoadMailConfig(f.settings); cfg.Password != "abcdefghijklmnop" {
		t.Fatalf("app password spaces not removed: %q", cfg.Password)
	}
	// An empty password leaves the stored one alone.
	f.do(http.MethodPut, "/api/v1/kindle/mail", `{"password":""}`, f.admin)
	if cfg := LoadMailConfig(f.settings); cfg.Password == "" {
		t.Fatal("empty password cleared the stored one")
	}
	if !isSecretSetting(SettingMailSMTPPassword) {
		t.Fatal("the SMTP password is not classified as a secret")
	}
	if rec := f.do(http.MethodPut, "/api/v1/kindle/mail", `{"from":"Books <b@gmail.com>"}`, f.admin); rec.Code != http.StatusBadRequest {
		t.Fatalf("display-name sender accepted: %d", rec.Code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
