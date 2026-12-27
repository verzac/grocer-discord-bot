package repositories_test

import (
	"context"
	"testing"
	"time"

	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
)

func TestUserSessionRepository(t *testing.T) {
	g := newMigratedDB(t)
	r := &repositories.UserSessionRepositoryImpl{DB: g}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	create := func(userID, hash string, expiry time.Time) *models.UserSession {
		s := &models.UserSession{
			DiscordUserID:                userID,
			RefreshTokenHash:             hash,
			RefreshTokenExpiry:           expiry,
			EncryptedDiscordAccessToken:  "access-" + hash,
			EncryptedDiscordRefreshToken: "refresh-" + hash,
			DiscordTokenExpiry:           expiry,
		}
		if err := r.CreateSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a := create("u1", "a", now.Add(time.Hour))
	b := create("u1", "b", now.Add(time.Hour))
	other := create("u2", "c", now.Add(time.Hour))

	newest, err := r.FindByDiscordUserID(ctx, "u1")
	if err != nil || newest == nil || newest.ID != b.ID {
		t.Fatalf("FindByDiscordUserID should return the newest session %d, got %+v %v", b.ID, newest, err)
	}
	list, err := r.ListByDiscordUserID(ctx, "u1")
	if err != nil || len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("ListByDiscordUserID should return newest first, got %+v %v", list, err)
	}

	if s, err := r.FindByID(ctx, a.ID, "u2"); err != nil || s != nil {
		t.Fatalf("FindByID must be scoped to the user: %+v %v", s, err)
	}
	if s, err := r.FindByID(ctx, a.ID, "u1"); err != nil || s == nil || s.RefreshTokenHash != "a" {
		t.Fatalf("FindByID should find the user's session: %+v %v", s, err)
	}

	// Each update writes only its own columns.
	if updated, err := r.UpdateRefreshToken(ctx, a.ID, "a2", now.Add(2*time.Hour)); err != nil || !updated {
		t.Fatalf("UpdateRefreshToken: updated=%v err=%v", updated, err)
	}
	afterRefresh, err := r.FindByID(ctx, a.ID, "u1")
	if err != nil || afterRefresh == nil {
		t.Fatalf("session a not found: %v", err)
	}
	if afterRefresh.EncryptedDiscordAccessToken != "access-a" || afterRefresh.EncryptedDiscordRefreshToken != "refresh-a" || !afterRefresh.DiscordTokenExpiry.Equal(now.Add(time.Hour)) {
		t.Fatalf("UpdateRefreshToken must not change the Discord token columns: %+v", afterRefresh)
	}
	if updated, err := r.UpdateRefreshToken(ctx, 9999, "x", now); err != nil || updated {
		t.Fatalf("UpdateRefreshToken on a missing session should report false: updated=%v err=%v", updated, err)
	}
	if err := r.UpdateDiscordTokens(ctx, a.ID, "access-a2", "refresh-a2", now.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := r.FindByID(ctx, a.ID, "u1")
	if err != nil || got == nil {
		t.Fatalf("session a not found: %v", err)
	}
	if got.RefreshTokenHash != "a2" || !got.RefreshTokenExpiry.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("refresh token columns not updated, or overwritten by the Discord update: %+v", got)
	}
	if got.EncryptedDiscordAccessToken != "access-a2" || got.EncryptedDiscordRefreshToken != "refresh-a2" || !got.DiscordTokenExpiry.Equal(now.Add(3*time.Hour)) {
		t.Fatalf("discord token columns not updated: %+v", got)
	}
	if got.DiscordUserID != "u1" {
		t.Fatalf("other columns must be unchanged: %+v", got)
	}

	// DeleteByID is scoped to the user.
	if err := r.DeleteByID(ctx, a.ID, "u2"); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.FindByID(ctx, a.ID, "u1"); s == nil {
		t.Fatal("another user's DeleteByID must not delete the session")
	}
	if err := r.DeleteByID(ctx, a.ID, "u1"); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.FindByID(ctx, a.ID, "u1"); s != nil {
		t.Fatal("DeleteByID should delete the session")
	}
	if s, _ := r.FindByID(ctx, b.ID, "u1"); s == nil {
		t.Fatal("DeleteByID must not delete the user's other sessions")
	}

	// DeleteExpiredByDiscordUserID removes only that user's expired sessions.
	expired := create("u1", "d", now.Add(-time.Minute))
	expiredOther := create("u2", "e", now.Add(-time.Minute))
	if err := r.DeleteExpiredByDiscordUserID(ctx, "u1", now); err != nil {
		t.Fatal(err)
	}
	if s, _ := r.FindByID(ctx, expired.ID, "u1"); s != nil {
		t.Fatal("expired session should be deleted")
	}
	if s, _ := r.FindByID(ctx, b.ID, "u1"); s == nil {
		t.Fatal("unexpired session must survive")
	}
	if s, _ := r.FindByID(ctx, expiredOther.ID, "u2"); s == nil {
		t.Fatal("another user's expired session must survive")
	}
	if s, _ := r.FindByID(ctx, other.ID, "u2"); s == nil {
		t.Fatal("another user's session must survive")
	}
}
