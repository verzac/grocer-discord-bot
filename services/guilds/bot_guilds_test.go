package guilds

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/verzac/grocer-discord-bot/monitoring/groprometheus"
)

func ready(ids ...string) *discordgo.Ready {
	r := &discordgo.Ready{}
	for _, id := range ids {
		r.Guilds = append(r.Guilds, &discordgo.Guild{ID: id, Unavailable: true})
	}
	return r
}

func guildCreate(id string) *discordgo.GuildCreate {
	return &discordgo.GuildCreate{Guild: &discordgo.Guild{ID: id}}
}

func guildDelete(id string, unavailable bool) *discordgo.GuildDelete {
	return &discordgo.GuildDelete{Guild: &discordgo.Guild{ID: id, Unavailable: unavailable}}
}

func assertInGuild(t *testing.T, s *GuildsServiceImpl, id string, want bool) {
	t.Helper()
	got, err := s.IsBotInGuild(id)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != want {
		t.Fatalf("IsBotInGuild(%q) = %v, want %v", id, got, want)
	}
}

func TestBotGuilds_NotReady(t *testing.T) {
	s := &GuildsServiceImpl{}
	if _, err := s.IsBotInGuild("1"); !errors.Is(err, ErrBotGuildsNotReady) {
		t.Fatalf("got %v, want ErrBotGuildsNotReady", err)
	}

	// An empty READY is a real answer: the bot is in no servers.
	s.ApplyReady(ready())
	assertInGuild(t, s, "1", false)
}

func TestBotGuilds_JoinAndLeave(t *testing.T) {
	s := &GuildsServiceImpl{}
	s.ApplyReady(ready("1"))
	assertInGuild(t, s, "1", true)

	if s.ApplyGuildCreate(guildCreate("1")) {
		t.Fatal("GUILD_CREATE for a server from READY must not count as a join")
	}
	if !s.ApplyGuildCreate(guildCreate("2")) {
		t.Fatal("expected a join")
	}
	assertInGuild(t, s, "2", true)
	if got := s.BotGuildCount(); got != 2 {
		t.Fatalf("got %d guilds, want 2", got)
	}

	if !s.ApplyGuildDelete(guildDelete("1", false)) {
		t.Fatal("expected a leave")
	}
	if s.ApplyGuildDelete(guildDelete("1", false)) {
		t.Fatal("leaving an unknown server must not count as a leave")
	}
	assertInGuild(t, s, "1", false)
	assertInGuild(t, s, "2", true)
}

func TestBotGuilds_OutageKeepsMembership(t *testing.T) {
	s := &GuildsServiceImpl{}
	s.ApplyReady(ready("1"))
	if s.ApplyGuildDelete(guildDelete("1", true)) {
		t.Fatal("an outage must not count as a leave")
	}
	assertInGuild(t, s, "1", true)
	if s.ApplyGuildCreate(guildCreate("1")) {
		t.Fatal("recovering from an outage must not count as a join")
	}
}

func TestBotGuilds_NewSessionReplacesMembership(t *testing.T) {
	s := &GuildsServiceImpl{}
	s.ApplyReady(ready("1", "2"))
	s.ApplyReady(ready("2", "3"))
	assertInGuild(t, s, "1", false)
	assertInGuild(t, s, "2", true)
	assertInGuild(t, s, "3", true)
}

// Run with -race: API requests read membership while gateway events change it.
func TestBotGuilds_ConcurrentReads(t *testing.T) {
	s := &GuildsServiceImpl{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				_, _ = s.IsBotInGuild("1")
				_ = s.BotGuildCount()
			}
		})
	}
	s.ApplyReady(ready("1"))
	for i := range 100 {
		id := fmt.Sprintf("new-%d", i)
		s.ApplyGuildCreate(guildCreate(id))
		s.ApplyGuildDelete(guildDelete(id, false))
	}
	wg.Wait()
	assertInGuild(t, s, "1", true)
}

func TestBotGuilds_UpdatesServerCountMetric(t *testing.T) {
	assertCount := func(want float64) {
		t.Helper()
		if got := testutil.ToFloat64(groprometheus.DiscordServersGauge()); got != want {
			t.Fatalf("server count metric = %v, want %v", got, want)
		}
	}

	s := &GuildsServiceImpl{}
	s.ApplyReady(ready("1"))
	assertCount(1)
	s.ApplyGuildCreate(guildCreate("2"))
	assertCount(2)
	s.ApplyGuildDelete(guildDelete("2", true))
	assertCount(2)
	s.ApplyGuildDelete(guildDelete("2", false))
	assertCount(1)
}
