package handlers

import (
	"path/filepath"
	"testing"

	"github.com/verzac/grocer-discord-bot/db"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newMigratedDB(t *testing.T) *gorm.DB {
	t.Helper()
	changelog, err := filepath.Abs(filepath.Join("..", "db", "changelog"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROCER_BOT_DB_SOURCE_CHANGELOG", "file://"+changelog)
	g, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(g, zap.NewNop(), "local"); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestSaveGrohereConfigKeepsOtherSettings(t *testing.T) {
	g := newMigratedDB(t)
	repo := &repositories.GuildConfigRepositoryImpl{DB: g}
	if err := repo.Put(&models.GuildConfig{
		GuildID:                 "guild-1",
		UseEphemeral:            true,
		UseGrobulkAppend:        true,
		EnableAppIntents:        true,
		LastAnnouncementVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}

	if err := saveGrohereConfig(g, "guild-1", "channel-1", "message-1"); err != nil {
		t.Fatal(err)
	}

	got, err := repo.Get("guild-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.GrohereChannelID == nil || *got.GrohereChannelID != "channel-1" || got.GrohereMessageID == nil || *got.GrohereMessageID != "message-1" {
		t.Fatalf("grohere columns not updated: %+v", got)
	}
	if !got.UseEphemeral || !got.UseGrobulkAppend || !got.EnableAppIntents || got.LastAnnouncementVersion != 3 {
		t.Fatalf("other settings were overwritten: %+v", got)
	}
}

func TestSaveGrohereConfigCreatesRow(t *testing.T) {
	g := newMigratedDB(t)
	if err := saveGrohereConfig(g, "guild-2", "channel-2", "message-2"); err != nil {
		t.Fatal(err)
	}
	got, err := (&repositories.GuildConfigRepositoryImpl{DB: g}).Get("guild-2")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.GrohereMessageID == nil || *got.GrohereMessageID != "message-2" || got.EnableAppIntents {
		t.Fatalf("unexpected config: %+v", got)
	}
}
