package db

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqliteMigrate "github.com/golang-migrate/migrate/v4/database/sqlite"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMigration000015BackfillsAndReverts(t *testing.T) {
	changelog, err := filepath.Abs("changelog")
	if err != nil {
		t.Fatal(err)
	}
	g, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := g.DB()
	if err != nil {
		t.Fatal(err)
	}
	driver, err := sqliteMigrate.WithInstance(sqlDB, &sqliteMigrate.Config{})
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithDatabaseInstance("file://"+changelog, "gorm.db", driver)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Migrate(14); err != nil {
		t.Fatal(err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := sqlDB.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec("INSERT INTO user_sessions (id, discord_user_id, refresh_token_hash, refresh_token_expiry) VALUES (7, 'u1', 'a', '2030-01-01'), (8, 'u2', 'b', '2030-01-01')")
	exec("INSERT INTO intent_tokens (discord_user_id, token_hash, expires_at) VALUES ('u1', 'h1', '2030-01-01'), ('u2', 'h2', '2030-01-01'), ('u3', 'h3', '2030-01-01')")

	if err := m.Migrate(15); err != nil {
		t.Fatal(err)
	}
	sessionOf := func(userID string) sql.NullInt64 {
		t.Helper()
		var v sql.NullInt64
		if err := sqlDB.QueryRow("SELECT session_id FROM intent_tokens WHERE discord_user_id = ?", userID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := sessionOf("u1"); !v.Valid || v.Int64 != 7 {
		t.Fatalf("u1's token should be linked to session 7, got %+v", v)
	}
	if v := sessionOf("u2"); !v.Valid || v.Int64 != 8 {
		t.Fatalf("u2's token should be linked to session 8, got %+v", v)
	}
	var u3Tokens int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM intent_tokens WHERE discord_user_id = 'u3'").Scan(&u3Tokens); err != nil {
		t.Fatal(err)
	}
	if u3Tokens != 0 {
		t.Fatalf("u3 has no session; its token should be deleted, got %d", u3Tokens)
	}
	// After 000015 a user may hold one token per session.
	exec("INSERT INTO intent_tokens (discord_user_id, session_id, token_hash, expires_at) VALUES ('u1', 9, 'h4', '2030-01-01')")
	if _, err := sqlDB.Exec("INSERT INTO intent_tokens (discord_user_id, session_id, token_hash, expires_at) VALUES ('u1', 9, 'h5', '2030-01-01')"); err == nil {
		t.Fatal("a second token for the same session must be rejected")
	}

	// The down migration keeps each user's newest token and restores one token per user.
	if err := m.Migrate(14); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := sqlDB.QueryRow("SELECT COUNT(*) FROM intent_tokens WHERE discord_user_id = 'u1'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected one token for u1 after down migration, got %d", n)
	}
	var hash string
	if err := sqlDB.QueryRow("SELECT token_hash FROM intent_tokens WHERE discord_user_id = 'u1'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "h4" {
		t.Fatalf("down migration should keep u1's newest token, got %s", hash)
	}
	if _, err := sqlDB.Exec("INSERT INTO intent_tokens (discord_user_id, token_hash, expires_at) VALUES ('u1', 'h6', '2030-01-01')"); err == nil {
		t.Fatal("after the down migration a second token per user must be rejected")
	}
}
