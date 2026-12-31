package guilds

import (
	"context"
	"sync"

	"github.com/bwmarrin/discordgo"
	"github.com/verzac/grocer-discord-bot/dto"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

var (
	Service GuildsService
)

type GuildsService interface {
	ResetGuild(ctx context.Context, guildID string) error
	GetUserGuilds(ctx context.Context, userID string, sessionID uint) ([]dto.UserGuild, error)
	ApplyReady(r *discordgo.Ready)
	ApplyGuildCreate(g *discordgo.GuildCreate) (joined bool)
	ApplyGuildDelete(g *discordgo.GuildDelete) (left bool)
	IsBotInGuild(guildID string) (bool, error)
	BotGuildCount() int
	BotGuildIDs() []string
}

type GuildsServiceImpl struct {
	db     *gorm.DB
	logger *zap.Logger

	botGuildsMu sync.RWMutex
	botGuildIDs map[string]struct{} // nil until the first READY
}

func Init(db *gorm.DB, logger *zap.Logger) {
	if Service == nil {
		Service = &GuildsServiceImpl{db: db, logger: logger.Named("guilds")}
	}
}
