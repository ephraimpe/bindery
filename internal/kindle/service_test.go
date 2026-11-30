package kindle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/vavallee/bindery/internal/auth"
	"github.com/vavallee/bindery/internal/db"
	"github.com/vavallee/bindery/internal/models"
)

type fakeSender struct {
	mu   sync.Mutex
	sent []Message
	err  error
}

func (f *fakeSender) Send(_ context.Context, _ Config, m Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeSender) to() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent {
		out = append(out, m.To)
	}
	return out
}

type fakeUsers map[int64]*db.User

func (f fakeUsers) GetByID(_ context.Context, id int64) (*db.User, error) { return f[id], nil }

type fakeDeliveries struct {
	mu   sync.Mutex
	rows []db.KindleDelivery
}

func (f *fakeDeliveries) Record(_ context.Context, d *db.KindleDelivery) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, *d)
	return nil
}

func (f *fakeDeliveries) SentOnImport(_ context.Context, userID, bookID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range f.rows {
		if d.UserID == userID && d.BookID != nil && *d.BookID == bookID && d.Source == db.KindleSourceImport && d.Status == db.KindleStatusSent {
			return true, nil
		}
	}
	return false, nil
}

type fakeRequests map[int64][]int64

func (f fakeRequests) ApprovedBookRequesters(_ context.Context, bookID int64) ([]int64, error) {
	return f[bookID], nil
}

type fakeFiles map[int64][]models.BookFile

func (f fakeFiles) ListByBook(_ context.Context, bookID int64) ([]models.BookFile, error) {
	return f[bookID], nil
}

func strp(s string) *string { return &s }

var readyCfg = Config{Host: "smtp.example.com", Port: 587, Username: "u", Password: "p", From: "books@example.com"}

func writeBook(t *testing.T, name string, size int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func newTestService(sender Sender, users fakeUsers, dl *fakeDeliveries, reqs fakeRequests, files fakeFiles) *Service {
	return NewService(context.Background(), func() Config { return readyCfg }, sender, users, dl, reqs, files)
}

func TestOnImportSendsToRequestersOnly(t *testing.T) {
	epub := writeBook(t, "dune.epub", 1024)
	users := fakeUsers{
		1: {ID: 1, Username: "admin", Role: auth.RoleAdmin, KindleEmail: strp("admin@kindle.com")},
		2: {ID: 2, Username: "alice", Role: auth.RoleRequester, KindleEmail: strp("alice@kindle.com")},
		3: {ID: 3, Username: "bob", Role: auth.RoleRequester, KindleEmail: strp("bob@kindle.com")},
		4: {ID: 4, Username: "carol", Role: auth.RoleRequester}, // no address
	}
	sender := &fakeSender{}
	dl := &fakeDeliveries{}
	svc := newTestService(sender, users, dl, fakeRequests{10: {2, 4}}, nil)

	// Owned by the admin, requested by alice and carol: only alice gets it.
	svc.OnImport(context.Background(), &models.Book{ID: 10, Title: "Dune", OwnerUserID: 1}, []string{epub})
	svc.Wait()
	if got := sender.to(); len(got) != 1 || got[0] != "alice@kindle.com" {
		t.Fatalf("sent to %v, want only alice", got)
	}
	if len(dl.rows) != 1 || dl.rows[0].Status != db.KindleStatusSent || dl.rows[0].Source != db.KindleSourceImport {
		t.Fatalf("deliveries %+v", dl.rows)
	}

	// A second import of the same book does not mail alice again.
	svc.OnImport(context.Background(), &models.Book{ID: 10, Title: "Dune", OwnerUserID: 1}, []string{epub})
	svc.Wait()
	if got := sender.to(); len(got) != 1 {
		t.Fatalf("re-import sent again: %v", got)
	}

	// A requester who owns a book (an author request) gets it without a
	// book request.
	svc.OnImport(context.Background(), &models.Book{ID: 11, Title: "Emma", OwnerUserID: 3}, []string{epub})
	svc.Wait()
	if got := sender.to(); len(got) != 2 || got[1] != "bob@kindle.com" {
		t.Fatalf("sent to %v, want bob second", got)
	}

	// An admin's own book goes to nobody, even with an address.
	svc.OnImport(context.Background(), &models.Book{ID: 12, Title: "Admin's", OwnerUserID: 1}, []string{epub})
	svc.Wait()
	if got := sender.to(); len(got) != 2 {
		t.Fatalf("admin book was sent: %v", got)
	}
}

func TestOnImportSkipsRefusedFormats(t *testing.T) {
	azw := writeBook(t, "book.azw3", 1024)
	users := fakeUsers{2: {ID: 2, Username: "alice", Role: auth.RoleRequester, KindleEmail: strp("alice@kindle.com")}}
	sender := &fakeSender{}
	dl := &fakeDeliveries{}
	svc := newTestService(sender, users, dl, fakeRequests{10: {2}}, nil)
	svc.OnImport(context.Background(), &models.Book{ID: 10, Title: "B"}, []string{azw})
	svc.Wait()
	if len(sender.sent) != 0 {
		t.Fatal("an AZW3 was sent")
	}
	if len(dl.rows) != 1 || dl.rows[0].Status != db.KindleStatusFailed {
		t.Fatalf("want one failed record, got %+v", dl.rows)
	}
}

func TestOnImportRecordsSendFailure(t *testing.T) {
	epub := writeBook(t, "b.epub", 10)
	users := fakeUsers{2: {ID: 2, Username: "alice", Role: auth.RoleRequester, KindleEmail: strp("alice@kindle.com")}}
	dl := &fakeDeliveries{}
	svc := newTestService(&fakeSender{err: errors.New("535 bad credentials")}, users, dl, fakeRequests{10: {2}}, nil)
	svc.OnImport(context.Background(), &models.Book{ID: 10, Title: "B"}, []string{epub})
	svc.Wait()
	if len(dl.rows) != 1 || dl.rows[0].Status != db.KindleStatusFailed || dl.rows[0].Error == "" {
		t.Fatalf("want a failed record with the error, got %+v", dl.rows)
	}
	// A failed import send does not count as sent: a later import retries.
	if done, _ := dl.SentOnImport(context.Background(), 2, 10); done {
		t.Fatal("a failure counted as sent")
	}
}

func TestSendBook(t *testing.T) {
	epub := writeBook(t, "b.epub", 10)
	big := writeBook(t, "big.epub", MaxFileBytes+1)
	users := fakeUsers{
		2: {ID: 2, Username: "alice", Role: auth.RoleRequester, KindleEmail: strp("alice@kindle.com")},
		3: {ID: 3, Username: "bob", Role: auth.RoleRequester},
	}
	files := fakeFiles{
		10: {{BookID: 10, Format: models.MediaTypeEbook, Path: epub}},
		11: {{BookID: 11, Format: models.MediaTypeAudiobook, Path: "/l/a.m4b"}},
		12: {{BookID: 12, Format: models.MediaTypeEbook, Path: big}},
		13: {{BookID: 13, Format: models.MediaTypeEbook, Path: "/does/not/exist.epub"}},
	}
	sender := &fakeSender{}
	dl := &fakeDeliveries{}
	svc := newTestService(sender, users, dl, nil, files)
	ctx := context.Background()

	to, err := svc.SendBook(ctx, 2, &models.Book{ID: 10, Title: "B"})
	svc.Wait()
	if err != nil || to != "alice@kindle.com" || len(sender.sent) != 1 {
		t.Fatalf("SendBook = %q, %v; sent %d", to, err, len(sender.sent))
	}
	if dl.rows[0].Source != db.KindleSourceManual {
		t.Errorf("source = %q, want manual", dl.rows[0].Source)
	}
	if _, err := svc.SendBook(ctx, 3, &models.Book{ID: 10}); !errors.Is(err, ErrNoAddress) {
		t.Errorf("no address: err = %v", err)
	}
	if _, err := svc.SendBook(ctx, 2, &models.Book{ID: 11}); !errors.Is(err, ErrNoFile) {
		t.Errorf("audiobook only: err = %v", err)
	}
	if _, err := svc.SendBook(ctx, 2, &models.Book{ID: 12}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: err = %v", err)
	}
	if _, err := svc.SendBook(ctx, 2, &models.Book{ID: 13}); !errors.Is(err, ErrNoFile) {
		t.Errorf("missing file: err = %v", err)
	}
	if !svc.Sendable(ctx, 10) || svc.Sendable(ctx, 11) {
		t.Error("Sendable disagrees with SendBook")
	}

	unconfigured := NewService(ctx, func() Config { return Config{} }, sender, users, dl, nil, files)
	if _, err := unconfigured.SendBook(ctx, 2, &models.Book{ID: 10}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("unconfigured: err = %v", err)
	}
}
