package routeguildconfig

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/labstack/echo/v4"
	"github.com/verzac/grocer-discord-bot/db"
	"github.com/verzac/grocer-discord-bot/dto"
	apimw "github.com/verzac/grocer-discord-bot/handlers/api/middleware"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/guilds"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	guildID  = "guild-1"
	adminID  = "admin-user"
	memberID = "member-user"
)

// fakeGuildsService: adminID is an Administrator of guildID, memberID is a plain member.
type fakeGuildsService struct{}

func (f *fakeGuildsService) ResetGuild(ctx context.Context, guildID string) error {
	return errors.New("not implemented")
}

func (f *fakeGuildsService) GetUserGuilds(ctx context.Context, userID string) ([]dto.UserGuild, error) {
	switch userID {
	case adminID:
		return []dto.UserGuild{{ID: guildID, Permissions: discordgo.PermissionAdministrator | discordgo.PermissionSendMessages}}, nil
	case memberID:
		return []dto.UserGuild{{ID: guildID, Permissions: discordgo.PermissionSendMessages}}, nil
	}
	return nil, nil
}

func newRepo(t *testing.T) *repositories.GuildConfigRepositoryImpl {
	t.Helper()
	changelog, err := filepath.Abs(filepath.Join("..", "..", "..", "db", "changelog"))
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
	return &repositories.GuildConfigRepositoryImpl{DB: g}
}

// call runs one request against the registered routes with an AuthContext standing in for AuthMiddleware.
// An empty userID means Basic (API client) auth.
func call(t *testing.T, repo repositories.GuildConfigRepository, method, userID, body string) (int, dto.GuildConfigResponse) {
	t.Helper()
	prev := guilds.Service
	guilds.Service = &fakeGuildsService{}
	t.Cleanup(func() { guilds.Service = prev })

	e := echo.New()
	Register(e, zap.NewNop(), repo)
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			return next(&apimw.AuthContext{Context: c, UserID: userID, GuildID: guildID})
		}
	})
	req := httptest.NewRequest(method, "/guild-config", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	var out dto.GuildConfigResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response: %v", err)
		}
	}
	return rec.Code, out
}

func TestGetDefaultsWithoutConfigRow(t *testing.T) {
	repo := newRepo(t)
	status, out := call(t, repo, http.MethodGet, memberID, "")
	if status != http.StatusOK {
		t.Fatalf("got %d, want 200", status)
	}
	want := dto.GuildConfigResponse{AppIntentsEnabled: false, UseEphemeral: false, UseGrobulkReplace: true, CanEdit: false}
	if out != want {
		t.Fatalf("got %+v, want %+v", out, want)
	}
}

func TestGetCanEdit(t *testing.T) {
	repo := newRepo(t)
	cases := []struct {
		name   string
		userID string
		want   bool
	}{
		{"admin", adminID, true},
		{"member", memberID, false},
		{"basic auth", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, out := call(t, repo, http.MethodGet, tc.userID, "")
			if status != http.StatusOK || out.CanEdit != tc.want {
				t.Fatalf("got status %d can_edit=%v, want 200 can_edit=%v", status, out.CanEdit, tc.want)
			}
		})
	}
}

func TestPatchByAdminPersistsAndKeepsOtherSettings(t *testing.T) {
	repo := newRepo(t)
	if err := repo.Put(&models.GuildConfig{GuildID: guildID, UseEphemeral: true, LastAnnouncementVersion: 2}); err != nil {
		t.Fatal(err)
	}
	status, out := call(t, repo, http.MethodPatch, adminID, `{"app_intents_enabled": true}`)
	if status != http.StatusOK || !out.AppIntentsEnabled || !out.UseEphemeral || !out.CanEdit {
		t.Fatalf("got status %d body %+v", status, out)
	}
	got, err := repo.Get(guildID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.EnableAppIntents || !got.UseEphemeral || got.LastAnnouncementVersion != 2 {
		t.Fatalf("unexpected stored config: %+v", got)
	}

	status, out = call(t, repo, http.MethodPatch, adminID, `{"app_intents_enabled": false}`)
	if status != http.StatusOK || out.AppIntentsEnabled {
		t.Fatalf("disable: got status %d body %+v", status, out)
	}
}

func TestPatchCreatesConfigRow(t *testing.T) {
	repo := newRepo(t)
	status, _ := call(t, repo, http.MethodPatch, adminID, `{"app_intents_enabled": true}`)
	if status != http.StatusOK {
		t.Fatalf("got %d, want 200", status)
	}
	got, err := repo.Get(guildID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.EnableAppIntents {
		t.Fatalf("unexpected stored config: %+v", got)
	}
}

func TestPatchRejected(t *testing.T) {
	cases := []struct {
		name, userID, body string
		want               int
	}{
		{"member", memberID, `{"app_intents_enabled": true}`, http.StatusForbidden},
		{"basic auth", "", `{"app_intents_enabled": true}`, http.StatusForbidden},
		{"empty body", adminID, ``, http.StatusBadRequest},
		{"empty object", adminID, `{}`, http.StatusBadRequest},
		{"null value", adminID, `{"app_intents_enabled": null}`, http.StatusBadRequest},
		{"unknown field", adminID, `{"app_intents_enabled": true, "use_ephemeral": true}`, http.StatusBadRequest},
		{"wrong type", adminID, `{"app_intents_enabled": "yes"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRepo(t)
			status, _ := call(t, repo, http.MethodPatch, tc.userID, tc.body)
			if status != tc.want {
				t.Fatalf("got %d, want %d", status, tc.want)
			}
			got, err := repo.Get(guildID)
			if err != nil {
				t.Fatal(err)
			}
			if got != nil {
				t.Fatalf("config must not be written on a rejected request: %+v", got)
			}
		})
	}
}
