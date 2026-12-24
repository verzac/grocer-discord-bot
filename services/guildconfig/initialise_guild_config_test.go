package guildconfig

import (
	"path/filepath"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/verzac/grocer-discord-bot/db"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/guilds"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestInitialiseGuildConfigUsesBotGuilds(t *testing.T) {
	changelog, err := filepath.Abs(filepath.Join("..", "..", "db", "changelog"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROCER_BOT_DB_SOURCE_CHANGELOG", "file://"+changelog)
	g, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(g, zap.NewNop(), "local"); err != nil {
		t.Fatal(err)
	}

	guildsSvc := &guilds.GuildsServiceImpl{}
	guildsSvc.ApplyReady(&discordgo.Ready{Guilds: []*discordgo.Guild{{ID: "1"}, {ID: "2"}}})
	guilds.Service = guildsSvc
	t.Cleanup(func() { guilds.Service = nil })

	(&GuildConfigServiceImpl{db: g, logger: zap.NewNop()}).InitialiseGuildConfig()

	repo := &repositories.GuildConfigRepositoryImpl{DB: g}
	for _, id := range []string{"1", "2"} {
		cfg, err := repo.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if cfg == nil || !cfg.UseGrobulkAppend {
			t.Fatalf("guild %s was not initialised: %+v", id, cfg)
		}
	}
}
