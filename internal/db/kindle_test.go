package db

import (
	"context"
	"errors"
	"testing"
)

func TestKindleEmailRoundTrip(t *testing.T) {
	database, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := context.Background()
	users := NewUserRepo(database)
	u, err := users.Create(ctx, "alice", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := users.GetByID(ctx, u.ID); got.KindleEmail != nil {
		t.Fatalf("new account has an address: %v", *got.KindleEmail)
	}
	addr := "alice@kindle.com"
	if err := users.SetKindleEmail(ctx, u.ID, &addr); err != nil {
		t.Fatal(err)
	}
	if got, _ := users.GetByID(ctx, u.ID); got.KindleEmail == nil || *got.KindleEmail != addr {
		t.Fatalf("address not stored: %+v", got.KindleEmail)
	}
	if err := users.SetKindleEmail(ctx, u.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := users.GetByID(ctx, u.ID); got.KindleEmail != nil {
		t.Fatal("address not cleared")
	}
	if err := users.SetKindleEmail(ctx, 9999, &addr); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: err = %v", err)
	}
}

func TestKindleDeliveriesAndRequesters(t *testing.T) {
	database, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := context.Background()
	users := NewUserRepo(database)
	alice, _ := users.Create(ctx, "alice", "h")
	bob, _ := users.Create(ctx, "bob", "h")
	for _, s := range []string{
		`INSERT INTO authors (id, foreign_id, name, sort_name) VALUES (1, 'OL1A', 'A', 'A')`,
		`INSERT INTO books (id, foreign_id, author_id, title, sort_title) VALUES (10, 'OL10W', 1, 'Dune', 'Dune')`,
	} {
		if _, err := database.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.Exec(`INSERT INTO requests (owner_user_id, kind, foreign_id, status, result_book_id) VALUES (?, 'book', 'OL10W', 'approved', 10)`, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO requests (owner_user_id, kind, foreign_id, status, result_book_id) VALUES (?, 'book', 'OL10W', 'pending', NULL)`, bob.ID); err != nil {
		t.Fatal(err)
	}
	ids, err := NewRequestRepo(database).ApprovedBookRequesters(ctx, 10)
	if err != nil || len(ids) != 1 || ids[0] != alice.ID {
		t.Fatalf("ApprovedBookRequesters = %v, %v; want only alice", ids, err)
	}

	repo := NewKindleDeliveryRepo(database)
	book := int64(10)
	if done, _ := repo.SentOnImport(ctx, alice.ID, 10); done {
		t.Fatal("sent before anything was recorded")
	}
	for _, d := range []*KindleDelivery{
		{UserID: alice.ID, BookID: &book, BookTitle: "Dune", Source: KindleSourceImport, Status: KindleStatusFailed, Error: "x"},
		{UserID: alice.ID, BookID: &book, BookTitle: "Dune", Source: KindleSourceManual, Status: KindleStatusSent},
	} {
		if err := repo.Record(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if done, _ := repo.SentOnImport(ctx, alice.ID, 10); done {
		t.Fatal("a failed import or a manual send counted as sent on import")
	}
	if err := repo.Record(ctx, &KindleDelivery{UserID: alice.ID, BookID: &book, BookTitle: "Dune", Source: KindleSourceImport, Status: KindleStatusSent}); err != nil {
		t.Fatal(err)
	}
	if done, _ := repo.SentOnImport(ctx, alice.ID, 10); !done {
		t.Fatal("sent on import not seen")
	}
	if err := repo.Record(ctx, &KindleDelivery{UserID: bob.ID, BookTitle: "Test", Source: KindleSourceTest, Status: KindleStatusSent}); err != nil {
		t.Fatal(err)
	}
	all, _ := repo.List(ctx, 0, 10)
	mine, _ := repo.List(ctx, alice.ID, 10)
	if len(all) != 4 || len(mine) != 3 || all[0].Username != "bob" {
		t.Fatalf("List: all %d (first %q), mine %d", len(all), all[0].Username, len(mine))
	}
	// Deleting the book keeps the record.
	if _, err := database.Exec(`DELETE FROM books WHERE id = 10`); err != nil {
		t.Fatal(err)
	}
	if mine, _ := repo.List(ctx, alice.ID, 10); len(mine) != 3 || mine[0].BookID != nil {
		t.Fatalf("after book delete: %+v", mine)
	}
}
