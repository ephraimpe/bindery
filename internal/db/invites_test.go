package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestInviteRedeem(t *testing.T) {
	database, err := OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := context.Background()
	users := NewUserRepo(database)
	admin, err := users.CreateFirstAdmin(ctx, "admin", "h")
	if err != nil {
		t.Fatal(err)
	}
	invites := NewInviteRepo(database)
	now := time.Now().UTC()
	if _, err := invites.Create(ctx, "AAAAAAAAAAAAAAAA", "for alice", admin.ID, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := invites.Create(ctx, "BBBBBBBBBBBBBBBB", "", admin.ID, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	signup := InviteSignup{Code: "AAAAAAAAAAAAAAAA", Username: "alice", PasswordHash: "h", Role: "requester", KindleEmail: "alice@kindle.com", AutoApprove: true}
	u, err := invites.Redeem(ctx, signup, now)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := users.GetByID(ctx, u.ID)
	if got.Role != "requester" || got.RequestsAutoApprove == nil || !*got.RequestsAutoApprove ||
		got.KindleEmail == nil || *got.KindleEmail != "alice@kindle.com" || got.SessionEpoch != 1 {
		t.Fatalf("created account %+v", got)
	}
	inv, _ := invites.Get(ctx, "AAAAAAAAAAAAAAAA")
	if inv.Usable(now) || inv.UsedBy == nil || *inv.UsedBy != u.ID {
		t.Fatalf("code not spent: %+v", inv)
	}

	// Used, expired and unknown codes all fail the same way.
	signup.Username = "alice2"
	for _, code := range []string{"AAAAAAAAAAAAAAAA", "BBBBBBBBBBBBBBBB", "CCCCCCCCCCCCCCCC"} {
		signup.Code = code
		if _, err := invites.Redeem(ctx, signup, now); !errors.Is(err, ErrInviteInvalid) {
			t.Errorf("code %s: err = %v, want ErrInviteInvalid", code, err)
		}
	}

	// A taken username leaves the code unspent.
	if _, err := invites.Create(ctx, "DDDDDDDDDDDDDDDD", "", admin.ID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	signup.Code, signup.Username = "DDDDDDDDDDDDDDDD", "admin"
	if _, err := invites.Redeem(ctx, signup, now); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("taken username: err = %v", err)
	}
	if inv, _ := invites.Get(ctx, "DDDDDDDDDDDDDDDD"); !inv.Usable(now) {
		t.Fatal("a refused sign up spent the code")
	}

	list, err := invites.List(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("List = %d, %v", len(list), err)
	}
	var usedBy string
	for _, i := range list {
		if i.Code == "AAAAAAAAAAAAAAAA" {
			usedBy = i.UsedByUsername
		}
	}
	if usedBy != "alice" {
		t.Errorf("used by = %q", usedBy)
	}
	if err := invites.Delete(ctx, "DDDDDDDDDDDDDDDD"); err != nil {
		t.Fatal(err)
	}
	if err := invites.Delete(ctx, "DDDDDDDDDDDDDDDD"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("second delete: err = %v", err)
	}
}
