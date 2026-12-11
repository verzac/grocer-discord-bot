package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/labstack/echo/v4"
	"github.com/verzac/grocer-discord-bot/auth"
	"github.com/verzac/grocer-discord-bot/dto"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/guilds"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type fakeIntentTokenRepo struct {
	byHash  map[string]*models.IntentToken
	lookups int
}

var _ repositories.IntentTokenRepository = &fakeIntentTokenRepo{}

func (f *fakeIntentTokenRepo) Upsert(ctx context.Context, token *models.IntentToken) error {
	return errors.New("not implemented")
}

func (f *fakeIntentTokenRepo) FindByTokenHash(ctx context.Context, hash string) (*models.IntentToken, error) {
	f.lookups++
	return f.byHash[hash], nil
}

func (f *fakeIntentTokenRepo) DeleteByDiscordUserID(ctx context.Context, discordUserID string) error {
	return errors.New("not implemented")
}

const (
	validIntentToken   = "gbi_valid"
	expiredIntentToken = "gbi_expired"
)

func newFakeIntentTokenRepo() *fakeIntentTokenRepo {
	return &fakeIntentTokenRepo{byHash: map[string]*models.IntentToken{
		auth.HashIntentToken(validIntentToken): {
			ID: 1, DiscordUserID: "user-1", ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
		auth.HashIntentToken(expiredIntentToken): {
			ID: 2, DiscordUserID: "user-2", ExpiresAt: time.Now().UTC().Add(-time.Second),
		},
	}}
}

func TestMain(m *testing.M) {
	issuer, err := auth.NewJWTIssuer([]byte("test-signing-key"))
	if err != nil {
		panic(err)
	}
	auth.DefaultJWTIssuer = issuer
	os.Exit(m.Run())
}

// runAuth runs AuthMiddleware for one request and reports the HTTP status the middleware chose
// (200 if it called next).
func runAuth(t *testing.T, repo *fakeIntentTokenRepo, method, path, authHeader string) (status int, nextCalled bool) {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	h := AuthMiddleware(nil, repo, &fakeGuildConfigRepo{}, zap.NewNop(), "test", nil)(func(c echo.Context) error {
		nextCalled = true
		return c.NoContent(http.StatusOK)
	})
	err := h(c)
	if err == nil {
		return rec.Code, nextCalled
	}
	var he *echo.HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("unexpected non-HTTP error: %v", err)
	}
	return he.Code, nextCalled
}

func TestIntentTokenRejectedOutsidePostGroceries(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodGet, "/grocery-lists"},
		{http.MethodGet, "/groceries"},
		{http.MethodDelete, "/groceries"},
		{http.MethodDelete, "/groceries/1"},
		{http.MethodPost, "/grocery-lists"},
		{http.MethodPost, "/auth/logout"},
		{http.MethodPost, "/auth/intent-token"},
		{http.MethodGet, "/guilds"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			repo := newFakeIntentTokenRepo()
			status, nextCalled := runAuth(t, repo, tc.method, tc.path, "Bearer "+validIntentToken)
			if status != http.StatusForbidden || nextCalled {
				t.Fatalf("got status %d nextCalled=%v, want 403 without next", status, nextCalled)
			}
			if repo.lookups != 0 {
				t.Fatalf("token should not be looked up for a disallowed route")
			}
		})
	}
}

func TestIntentTokenUnknownOrExpired(t *testing.T) {
	for _, token := range []string{"gbi_garbage", expiredIntentToken} {
		t.Run(token, func(t *testing.T) {
			repo := newFakeIntentTokenRepo()
			status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+token)
			if status != http.StatusUnauthorized || nextCalled {
				t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
			}
		})
	}
}

func TestIntentTokenValidRunsGuildCheck(t *testing.T) {
	repo := newFakeIntentTokenRepo()
	// No X-Guild-ID: the shared guild check runs and rejects with 400, the same as the JWT path.
	status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
	if status != http.StatusBadRequest || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 400 without next", status, nextCalled)
	}
	if repo.lookups != 1 {
		t.Fatalf("expected one token lookup, got %d", repo.lookups)
	}
}

func TestAuthPathExemptions(t *testing.T) {
	repo := newFakeIntentTokenRepo()
	for _, path := range []string{"/auth/intent-token", "/auth/logout"} {
		status, nextCalled := runAuth(t, repo, http.MethodPost, path, "")
		if status != http.StatusUnauthorized || nextCalled {
			t.Fatalf("%s: got status %d nextCalled=%v, want 401 without next", path, status, nextCalled)
		}
	}
	for _, path := range []string{"/auth/token", "/auth/refresh"} {
		status, nextCalled := runAuth(t, repo, http.MethodPost, path, "")
		if status != http.StatusOK || !nextCalled {
			t.Fatalf("%s: got status %d nextCalled=%v, want pass-through", path, status, nextCalled)
		}
	}
}

func TestIntentTokenWithoutOAuthSetup(t *testing.T) {
	issuer := auth.DefaultJWTIssuer
	auth.DefaultJWTIssuer = nil
	t.Cleanup(func() { auth.DefaultJWTIssuer = issuer })

	repo := newFakeIntentTokenRepo()
	status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
	if status != http.StatusUnauthorized || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
	}
	if repo.lookups != 0 {
		t.Fatalf("token should not be looked up without OAuth setup")
	}
}

func TestInvalidIntentTokensAreRateLimited(t *testing.T) {
	repo := newFakeIntentTokenRepo()
	e := echo.New()
	h := AuthMiddleware(nil, repo, &fakeGuildConfigRepo{}, zap.NewNop(), "test", nil)(func(c echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	const requests = 40
	limited := 0
	for i := 0; i < requests; i++ {
		req := httptest.NewRequest(http.MethodPost, "/groceries", nil)
		req.Header.Set("Authorization", "Bearer gbi_garbage")
		rec := httptest.NewRecorder()
		err := h(e.NewContext(req, rec))
		// Echo's rate limiter writes its 429 through c.Error and returns nil.
		code := rec.Code
		var he *echo.HTTPError
		if errors.As(err, &he) {
			code = he.Code
		} else if err != nil {
			t.Fatalf("request %d: unexpected error %v", i, err)
		}
		switch code {
		case http.StatusTooManyRequests:
			limited++
		case http.StatusUnauthorized:
		default:
			t.Fatalf("request %d: unexpected status %d", i, code)
		}
	}
	if limited == 0 {
		t.Fatalf("expected some of %d invalid-token requests from one IP to be rate limited", requests)
	}
	if repo.lookups+limited != requests {
		t.Fatalf("rate-limited requests must not reach the token lookup: lookups=%d limited=%d", repo.lookups, limited)
	}
}

func TestIntentTokensDisabled(t *testing.T) {
	t.Setenv("DISABLE_INTENT_TOKENS", "true")

	repo := newFakeIntentTokenRepo()
	status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
	if status != http.StatusUnauthorized || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
	}
	if repo.lookups != 0 {
		t.Fatalf("token should not be looked up while intent tokens are disabled")
	}

	status, _ = runAuth(t, repo, http.MethodGet, "/grocery-lists", "Bearer "+validIntentToken)
	if status != http.StatusForbidden {
		t.Fatalf("disallowed routes should still return 403, got %d", status)
	}
}

type fakeGuildConfigRepo struct {
	configs map[string]*models.GuildConfig
}

var _ repositories.GuildConfigRepository = &fakeGuildConfigRepo{}

func (f *fakeGuildConfigRepo) Get(guildID string) (*models.GuildConfig, error) {
	return f.configs[guildID], nil
}

func (f *fakeGuildConfigRepo) Put(g *models.GuildConfig) error { return errors.New("not implemented") }

func (f *fakeGuildConfigRepo) WithTX(db *gorm.DB) repositories.GuildConfigRepository { return f }

func (f *fakeGuildConfigRepo) Commit() error { return nil }

func (f *fakeGuildConfigRepo) Rollback() error { return nil }

// fakeGuildsService reports every user as a member of memberGuildID.
type fakeGuildsService struct {
	memberGuildID string
}

func (f *fakeGuildsService) ResetGuild(ctx context.Context, guildID string) error {
	return errors.New("not implemented")
}

func (f *fakeGuildsService) GetUserGuilds(ctx context.Context, userID string) ([]dto.UserGuild, error) {
	return []dto.UserGuild{{ID: f.memberGuildID}}, nil
}

const testGuildID = "guild-1"

// runGuildAuth runs AuthMiddleware for a request with X-Guild-ID set to a guild that both the user and the bot are in.
func runGuildAuth(t *testing.T, configs map[string]*models.GuildConfig, method, path, authHeader string) (status int, nextCalled bool) {
	t.Helper()
	prevGuilds := guilds.Service
	guilds.Service = &fakeGuildsService{memberGuildID: testGuildID}
	t.Cleanup(func() { guilds.Service = prevGuilds })

	sess := &discordgo.Session{State: discordgo.NewState()}
	sess.State.Guilds = append(sess.State.Guilds, &discordgo.Guild{ID: testGuildID})

	e := echo.New()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", authHeader)
	req.Header.Set(HeaderXGuildID, testGuildID)
	rec := httptest.NewRecorder()
	h := AuthMiddleware(nil, newFakeIntentTokenRepo(), &fakeGuildConfigRepo{configs: configs}, zap.NewNop(), "test", sess)(func(c echo.Context) error {
		nextCalled = true
		return c.NoContent(http.StatusOK)
	})
	err := h(e.NewContext(req, rec))
	if err == nil {
		return rec.Code, nextCalled
	}
	var he *echo.HTTPError
	if !errors.As(err, &he) {
		t.Fatalf("unexpected non-HTTP error: %v", err)
	}
	return he.Code, nextCalled
}

func TestIntentTokenGuildAppIntentsFlag(t *testing.T) {
	cases := []struct {
		name       string
		configs    map[string]*models.GuildConfig
		wantStatus int
	}{
		{"no config row", nil, http.StatusForbidden},
		{"disabled", map[string]*models.GuildConfig{testGuildID: {GuildID: testGuildID}}, http.StatusForbidden},
		{"enabled", map[string]*models.GuildConfig{testGuildID: {GuildID: testGuildID, EnableAppIntents: true}}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, nextCalled := runGuildAuth(t, tc.configs, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
			if status != tc.wantStatus || nextCalled != (tc.wantStatus == http.StatusOK) {
				t.Fatalf("got status %d nextCalled=%v, want %d", status, nextCalled, tc.wantStatus)
			}
		})
	}
}

func TestJWTUnaffectedByAppIntentsFlag(t *testing.T) {
	token, err := auth.DefaultJWTIssuer.Issue(context.Background(), "user-1")
	if err != nil {
		t.Fatalf("issue jwt: %v", err)
	}
	status, nextCalled := runGuildAuth(t, nil, http.MethodPost, "/groceries", "Bearer "+token)
	if status != http.StatusOK || !nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want pass-through", status, nextCalled)
	}
}
