package kindle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/vavallee/bindery/internal/auth"
	"github.com/vavallee/bindery/internal/db"
	"github.com/vavallee/bindery/internal/models"
)

// Errors a manual send can answer before anything is queued.
var (
	ErrNotConfigured = errors.New("sending to Kindle is not set up yet")
	ErrNoAddress     = errors.New("no Kindle address is set for this account")
	ErrNoFile        = errors.New("no file of this book can be sent to a Kindle")
	ErrTooLarge      = errors.New("the book's file is too large to email")
)

// Users is the slice of the user repository the service needs. It and the
// interfaces below let tests supply small fakes.
type Users interface {
	GetByID(ctx context.Context, id int64) (*db.User, error)
}

// Deliveries records send attempts.
type Deliveries interface {
	Record(ctx context.Context, d *db.KindleDelivery) error
	SentOnImport(ctx context.Context, userID, bookID int64) (bool, error)
}

// Requests finds who asked for a book.
type Requests interface {
	ApprovedBookRequesters(ctx context.Context, bookID int64) ([]int64, error)
}

// Files lists a book's files.
type Files interface {
	ListByBook(ctx context.Context, bookID int64) ([]models.BookFile, error)
}

// Service sends books to Kindles. It is safe for concurrent use. Sends run one
// at a time in the background so a slow mail server never holds up an import
// or a request, and a burst of imports does not hold several books in memory
// at once.
type Service struct {
	loadCfg    func() Config
	sender     Sender
	users      Users
	deliveries Deliveries
	requests   Requests
	files      Files

	sendMu sync.Mutex
	wg     sync.WaitGroup
	// base outlives the request or import that queued a send.
	base context.Context
}

// NewService builds a Service. loadCfg is read on every send, so a change in
// Settings takes effect without a restart.
func NewService(base context.Context, loadCfg func() Config, sender Sender, users Users, deliveries Deliveries, requests Requests, files Files) *Service {
	if base == nil {
		base = context.Background()
	}
	return &Service{base: base, loadCfg: loadCfg, sender: sender, users: users, deliveries: deliveries, requests: requests, files: files}
}

// Wait blocks until every queued send has finished. For tests and shutdown.
func (s *Service) Wait() { s.wg.Wait() }

// Configured reports whether the mail account is ready, and why not.
func (s *Service) Configured() (bool, string) {
	return s.loadCfg().Ready()
}

// OnImport is called after a book's ebook files are imported for the first
// time (not for an upgrade). Everyone whose request for the book was approved,
// and the book's owner when that owner is a requester, gets it on their Kindle
// if their account has an address. A book an admin or a full user added gets
// sent to nobody: they did not ask for it on a Kindle. An account that was
// already sent this book on import is skipped. The work runs in the
// background; OnImport returns at once.
func (s *Service) OnImport(ctx context.Context, book *models.Book, paths []string) {
	if s == nil || book == nil || book.ID == 0 {
		return
	}
	bookID, title, owner := book.ID, book.Title, book.OwnerUserID
	files := append([]string(nil), paths...)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx := context.WithoutCancel(ctx)
		ids, err := s.requests.ApprovedBookRequesters(ctx, bookID)
		if err != nil {
			slog.Warn("kindle: could not list who requested the book", "book_id", bookID, "error", err)
		}
		if owner != 0 && !containsID(ids, owner) {
			if u, err := s.users.GetByID(ctx, owner); err == nil && u != nil && u.Role == auth.RoleRequester {
				ids = append(ids, owner)
			}
		}
		if len(ids) == 0 {
			slog.Debug("kindle: imported book has no requester to send it to", "title", title)
			return
		}
		var recipients []*db.User
		for _, id := range ids {
			u, err := s.users.GetByID(ctx, id)
			if err != nil || u == nil {
				continue
			}
			if u.KindleEmail == nil || *u.KindleEmail == "" {
				slog.Info("kindle: requester has no Kindle address, not sending", "title", title, "user", u.Username)
				continue
			}
			if done, err := s.deliveries.SentOnImport(ctx, u.ID, bookID); err == nil && done {
				slog.Info("kindle: already sent on an earlier import, not sending again", "title", title, "user", u.Username)
				continue
			}
			recipients = append(recipients, u)
		}
		if len(recipients) == 0 {
			return
		}
		if ok, why := s.loadCfg().Ready(); !ok {
			slog.Warn("kindle: not sending, mail is not set up", "reason", why, "title", title)
			for _, u := range recipients {
				s.record(ctx, u, &bookID, title, "", db.KindleSourceImport, ErrNotConfigured)
			}
			return
		}
		path, why := PickFile(files)
		if path == "" {
			slog.Warn("kindle: not sending", "reason", why, "title", title)
			for _, u := range recipients {
				s.record(ctx, u, &bookID, title, "", db.KindleSourceImport, errors.New(why))
			}
			return
		}
		for _, u := range recipients {
			s.deliver(ctx, u, &bookID, title, path, db.KindleSourceImport)
		}
	}()
}

// SendBook queues one of the library's books for the account userID. The
// checks that can fail fast (no address, mail not set up, no sendable file,
// too large) answer here; the send itself runs in the background and is
// recorded in kindle_deliveries. It returns the address the book will go to.
func (s *Service) SendBook(ctx context.Context, userID int64, book *models.Book) (string, error) {
	if ok, _ := s.loadCfg().Ready(); !ok {
		return "", ErrNotConfigured
	}
	u, err := s.users.GetByID(ctx, userID)
	if err != nil {
		return "", err
	}
	if u == nil || u.KindleEmail == nil || *u.KindleEmail == "" {
		return "", ErrNoAddress
	}
	path, err := s.bookFile(ctx, book.ID)
	if err != nil {
		return "", err
	}
	bookID, title := book.ID, book.Title
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.deliver(context.WithoutCancel(ctx), u, &bookID, title, path, db.KindleSourceManual)
	}()
	return *u.KindleEmail, nil
}

// bookFile picks the file of bookID to send, checking it exists and fits.
func (s *Service) bookFile(ctx context.Context, bookID int64) (string, error) {
	files, err := s.files.ListByBook(ctx, bookID)
	if err != nil {
		return "", err
	}
	var paths []string
	for _, f := range files {
		if f.Format == models.MediaTypeEbook {
			paths = append(paths, f.Path)
		}
	}
	path, why := PickFile(paths)
	if path == "" {
		return "", fmt.Errorf("%w: %s", ErrNoFile, why)
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return "", fmt.Errorf("%w: the file is missing from disk", ErrNoFile)
	}
	if st.Size() > MaxFileBytes {
		return "", fmt.Errorf("%w (%d MB, the limit is %d MB)", ErrTooLarge, st.Size()>>20, MaxFileBytes>>20)
	}
	return path, nil
}

// Sendable reports whether bookID has a file that could be sent now.
func (s *Service) Sendable(ctx context.Context, bookID int64) bool {
	_, err := s.bookFile(ctx, bookID)
	return err == nil
}

// SendTest sends a small text document to addr synchronously, so the admin
// sees the SMTP server's answer straight away. Amazon turns it into a
// document on the Kindle, which proves the approved sender list too.
func (s *Service) SendTest(ctx context.Context, userID int64, addr string) error {
	cfg := s.loadCfg()
	if ok, why := cfg.Ready(); !ok {
		return fmt.Errorf("%w: %s", ErrNotConfigured, why)
	}
	msg := Message{
		To:          addr,
		Subject:     "Bindery test",
		Body:        "This is a test from Bindery. If it shows up on your Kindle, sending works.",
		Filename:    "Bindery test.txt",
		ContentType: "text/plain; charset=utf-8",
		Data:        []byte("Bindery test document.\n\nIf you can read this on your Kindle, books sent from Bindery will arrive too.\n"),
	}
	err := s.sender.Send(ctx, cfg, msg)
	if s.deliveries != nil && userID != 0 {
		d := &db.KindleDelivery{UserID: userID, BookTitle: "Test message", Recipient: addr, Source: db.KindleSourceTest, Status: db.KindleStatusSent}
		if err != nil {
			d.Status, d.Error = db.KindleStatusFailed, err.Error()
		}
		if rerr := s.deliveries.Record(ctx, d); rerr != nil {
			slog.Warn("kindle: could not record the test", "error", rerr)
		}
	}
	return err
}

// deliver sends one book to one account and records the outcome.
func (s *Service) deliver(ctx context.Context, u *db.User, bookID *int64, title, path, source string) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	err := s.sendFile(ctx, *u.KindleEmail, title, path)
	if err != nil {
		slog.Warn("kindle: failed", "title", title, "user", u.Username, "to", *u.KindleEmail, "source", source, "error", err)
	} else {
		slog.Info("kindle: sent", "title", title, "user", u.Username, "to", *u.KindleEmail, "source", source, "file", path)
	}
	s.record(ctx, u, bookID, title, path, source, err)
}

func (s *Service) sendFile(ctx context.Context, to, title, path string) error {
	cfg := s.loadCfg()
	if ok, why := cfg.Ready(); !ok {
		return fmt.Errorf("%w: %s", ErrNotConfigured, why)
	}
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if st.Size() > MaxFileBytes {
		return fmt.Errorf("%w (%d MB, the limit is %d MB)", ErrTooLarge, st.Size()>>20, MaxFileBytes>>20)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- a library path from book_files, not user input
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return s.sender.Send(ctx, cfg, Message{
		To:          to,
		Subject:     title,
		Body:        "Sent by Bindery: " + strings.TrimSpace(title),
		Filename:    AttachmentName(title, path),
		ContentType: ContentType(path),
		Data:        data,
	})
}

func (s *Service) record(ctx context.Context, u *db.User, bookID *int64, title, path, source string, sendErr error) {
	if s.deliveries == nil {
		return
	}
	d := &db.KindleDelivery{
		UserID: u.ID, BookID: bookID, BookTitle: title, Path: path, Source: source, Status: db.KindleStatusSent,
	}
	if u.KindleEmail != nil {
		d.Recipient = *u.KindleEmail
	}
	if sendErr != nil {
		d.Status, d.Error = db.KindleStatusFailed, sendErr.Error()
	}
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.deliveries.Record(rctx, d); err != nil {
		slog.Warn("kindle: could not record the delivery", "title", title, "error", err)
	}
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
