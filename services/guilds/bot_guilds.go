package guilds

import (
	"maps"
	"slices"

	"github.com/bwmarrin/discordgo"
	"github.com/labstack/echo/v4"
)

// ErrBotGuildsNotReady means Discord has not sent the bot's server list yet, so membership is unknown.
var ErrBotGuildsNotReady = echo.NewHTTPError(503, "GroceryBot is still connecting to Discord; please try again shortly.")

// The Apply* methods must be called in gateway order, otherwise a late READY could overwrite a newer join.
// main.go calls them from synchronous discordgo handlers.

// ApplyReady replaces the set of servers the bot is in. READY lists servers as unavailable stubs; they count as
// members.
func (s *GuildsServiceImpl) ApplyReady(r *discordgo.Ready) {
	ids := make(map[string]struct{}, len(r.Guilds))
	for _, g := range r.Guilds {
		ids[g.ID] = struct{}{}
	}
	s.botGuildsMu.Lock()
	defer s.botGuildsMu.Unlock()
	s.botGuildIDs = ids
}

// ApplyGuildCreate returns true if the bot joined a new server. It returns false for servers that are already known,
// such as when Discord sends the details of each server after READY or when a server recovers from an outage.
func (s *GuildsServiceImpl) ApplyGuildCreate(g *discordgo.GuildCreate) bool {
	s.botGuildsMu.Lock()
	defer s.botGuildsMu.Unlock()
	if s.botGuildIDs == nil {
		return false // READY always comes first and has the full list
	}
	if _, ok := s.botGuildIDs[g.ID]; ok {
		return false
	}
	s.botGuildIDs[g.ID] = struct{}{}
	return true
}

// ApplyGuildDelete returns true if the bot left a server. Discord also sends GUILD_DELETE with unavailable set when a
// server has an outage; the bot is still a member then.
func (s *GuildsServiceImpl) ApplyGuildDelete(g *discordgo.GuildDelete) bool {
	if g.Unavailable {
		return false
	}
	s.botGuildsMu.Lock()
	defer s.botGuildsMu.Unlock()
	if _, ok := s.botGuildIDs[g.ID]; !ok {
		return false
	}
	delete(s.botGuildIDs, g.ID)
	return true
}

// IsBotInGuild returns ErrBotGuildsNotReady until the first READY.
func (s *GuildsServiceImpl) IsBotInGuild(guildID string) (bool, error) {
	s.botGuildsMu.RLock()
	defer s.botGuildsMu.RUnlock()
	if s.botGuildIDs == nil {
		return false, ErrBotGuildsNotReady
	}
	_, ok := s.botGuildIDs[guildID]
	return ok, nil
}

func (s *GuildsServiceImpl) BotGuildCount() int {
	s.botGuildsMu.RLock()
	defer s.botGuildsMu.RUnlock()
	return len(s.botGuildIDs)
}

func (s *GuildsServiceImpl) BotGuildIDs() []string {
	s.botGuildsMu.RLock()
	defer s.botGuildsMu.RUnlock()
	return slices.Collect(maps.Keys(s.botGuildIDs))
}
