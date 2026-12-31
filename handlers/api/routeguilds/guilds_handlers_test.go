package routeguilds

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/labstack/echo/v4"
	"github.com/verzac/grocer-discord-bot/dto"
	apimw "github.com/verzac/grocer-discord-bot/handlers/api/middleware"
	"github.com/verzac/grocer-discord-bot/services/guilds"
)

// fakeGuildsService tracks bot servers for real and stubs the user's servers.
type fakeGuildsService struct {
	guilds.GuildsServiceImpl
	sessionIDs []uint
}

func (f *fakeGuildsService) GetUserGuilds(ctx context.Context, userID string, sessionID uint) ([]dto.UserGuild, error) {
	f.sessionIDs = append(f.sessionIDs, sessionID)
	return []dto.UserGuild{{ID: "1", Name: "One"}, {ID: "2", Name: "Two"}}, nil
}

func getGuilds(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			return next(&apimw.AuthContext{Context: c, UserID: "user-1", SessionID: 7})
		}
	})
	Register(e)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/guilds", nil))
	return rec
}

func assertGuilds(t *testing.T, want string) {
	t.Helper()
	rec := getGuilds(t)
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
		t.Fatalf("got %d %s, want 200 %s", rec.Code, got, want)
	}
}

func TestGetGuilds(t *testing.T) {
	svc := &fakeGuildsService{}
	guilds.Service = svc
	t.Cleanup(func() { guilds.Service = nil })

	if rec := getGuilds(t); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("before READY: got %d %s, want 503", rec.Code, rec.Body.String())
	}

	svc.ApplyReady(&discordgo.Ready{})
	assertGuilds(t, `{"guilds":[]}`)

	// The bot joins after its session started.
	svc.ApplyGuildCreate(&discordgo.GuildCreate{Guild: &discordgo.Guild{ID: "2"}})
	assertGuilds(t, `{"guilds":[{"id":"2","name":"Two","icon":""}]}`)

	for _, sid := range svc.sessionIDs {
		if sid != 7 {
			t.Fatalf("GetUserGuilds should get the caller's session 7, got %v", svc.sessionIDs)
		}
	}
}
