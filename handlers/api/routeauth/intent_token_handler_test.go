package routeauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/verzac/grocer-discord-bot/auth"
	apimw "github.com/verzac/grocer-discord-bot/handlers/api/middleware"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/demo"
	"go.uber.org/zap"
)

type fakeIntentTokenRepo struct {
	deletedFor      []string
	deletedSessions []uint
	upserted        []*models.IntentToken
}

var _ repositories.IntentTokenRepository = &fakeIntentTokenRepo{}

func (f *fakeIntentTokenRepo) Upsert(ctx context.Context, token *models.IntentToken) error {
	f.upserted = append(f.upserted, token)
	return nil
}

func (f *fakeIntentTokenRepo) FindByTokenHash(ctx context.Context, hash string) (*models.IntentToken, error) {
	return nil, nil
}

func (f *fakeIntentTokenRepo) DeleteByDiscordUserID(ctx context.Context, discordUserID string) error {
	f.deletedFor = append(f.deletedFor, discordUserID)
	return nil
}

func (f *fakeIntentTokenRepo) DeleteBySessionID(ctx context.Context, sessionID uint, discordUserID string) error {
	f.deletedSessions = append(f.deletedSessions, sessionID)
	return nil
}

func (f *fakeIntentTokenRepo) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	return nil
}

// fakeUserSessionRepo holds sessions ordered oldest first.
type fakeUserSessionRepo struct {
	sessions   []models.UserSession
	deletedIDs []uint
	deletedFor []string
}

var _ repositories.UserSessionRepository = &fakeUserSessionRepo{}

// newFakeUserSessionRepo: user-1 has sessions 1 and 3 (3 is newest), user-2 has session 2, the demo user has 4.
func newFakeUserSessionRepo() *fakeUserSessionRepo {
	return &fakeUserSessionRepo{sessions: []models.UserSession{
		{ID: 1, DiscordUserID: "user-1"},
		{ID: 2, DiscordUserID: "user-2"},
		{ID: 3, DiscordUserID: "user-1"},
		{ID: 4, DiscordUserID: demoUserID},
	}}
}

func (f *fakeUserSessionRepo) WithContext(ctx context.Context) repositories.UserSessionRepository {
	return f
}

func (f *fakeUserSessionRepo) CreateSession(ctx context.Context, session *models.UserSession) error {
	return errors.New("not implemented")
}

func (f *fakeUserSessionRepo) FindByRefreshTokenHash(ctx context.Context, hash string) (*models.UserSession, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeUserSessionRepo) FindByDiscordUserID(ctx context.Context, discordUserID string) (*models.UserSession, error) {
	for i := len(f.sessions) - 1; i >= 0; i-- {
		if f.sessions[i].DiscordUserID == discordUserID {
			s := f.sessions[i]
			return &s, nil
		}
	}
	return nil, nil
}

func (f *fakeUserSessionRepo) FindByID(ctx context.Context, id uint, discordUserID string) (*models.UserSession, error) {
	for _, s := range f.sessions {
		if s.ID == id && s.DiscordUserID == discordUserID {
			return &s, nil
		}
	}
	return nil, nil
}

func (f *fakeUserSessionRepo) ListByDiscordUserID(ctx context.Context, discordUserID string) ([]models.UserSession, error) {
	return nil, errors.New("not implemented")
}

func (f *fakeUserSessionRepo) UpdateRefreshToken(ctx context.Context, id uint, hash string, expiry time.Time) error {
	return errors.New("not implemented")
}

func (f *fakeUserSessionRepo) UpdateDiscordTokens(ctx context.Context, id uint, encAccess, encRefresh string, expiry time.Time) error {
	return errors.New("not implemented")
}

func (f *fakeUserSessionRepo) DeleteByID(ctx context.Context, id uint, discordUserID string) error {
	f.deletedIDs = append(f.deletedIDs, id)
	return nil
}

func (f *fakeUserSessionRepo) DeleteByDiscordUserID(ctx context.Context, discordUserID string) error {
	f.deletedFor = append(f.deletedFor, discordUserID)
	return nil
}

func (f *fakeUserSessionRepo) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	return errors.New("not implemented")
}

const demoUserID = "demo-user"

// serveAuthRoute calls an /auth route with an AuthContext built from authCtx, standing in for AuthMiddleware.
func serveAuthRoute(t *testing.T, sessions *fakeUserSessionRepo, repo *fakeIntentTokenRepo, path string, authCtx apimw.AuthContext) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("DEMO_USER_DISCORD_ID", demoUserID)
	t.Setenv("DEMO_LOGIN_PASSWORD", "pw")
	demo.Init(zap.NewNop(), nil)
	t.Cleanup(func() { demo.Service = nil })

	e := echo.New()
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			ac := authCtx
			ac.Context = c
			return next(&ac)
		}
	})
	Register(e, zap.NewNop(), &auth.OAuthSetup{}, sessions, repo)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
	return rec
}

// mintIntentToken calls POST /auth/intent-token for a JWT without a sid claim.
func mintIntentToken(t *testing.T, repo *fakeIntentTokenRepo, userID string, isIntentToken bool) *httptest.ResponseRecorder {
	t.Helper()
	return serveAuthRoute(t, newFakeUserSessionRepo(), repo, "/auth/intent-token",
		apimw.AuthContext{UserID: userID, IsIntentToken: isIntentToken})
}

func TestMintIntentToken(t *testing.T) {
	repo := &fakeIntentTokenRepo{}
	rec := mintIntentToken(t, repo, "user-1", false)
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	var body intentTokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.IntentToken, auth.IntentTokenPrefix) || body.ExpiresIn != 2592000 {
		t.Fatalf("unexpected body: %+v", body)
	}
	if len(repo.deletedFor) != 0 {
		t.Fatalf("mint should replace via upsert, not delete; got deletes for %v", repo.deletedFor)
	}
	if len(repo.upserted) != 1 {
		t.Fatalf("expected one token upserted, got %d", len(repo.upserted))
	}
	it := repo.upserted[0]
	if it.DiscordUserID != "user-1" || it.TokenHash != auth.HashIntentToken(body.IntentToken) {
		t.Fatalf("stored token does not match response: %+v", it)
	}
	if d := time.Until(it.ExpiresAt) - auth.DefaultIntentTokenTTL; d > time.Minute || d < -time.Minute {
		t.Fatalf("unexpected expiry %v", it.ExpiresAt)
	}
}

func TestMintIntentTokenForbidden(t *testing.T) {
	cases := map[string]struct {
		userID        string
		isIntentToken bool
	}{
		"demo user":    {demoUserID, false},
		"intent token": {"user-1", true},
		"basic auth":   {"", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &fakeIntentTokenRepo{}
			rec := mintIntentToken(t, repo, tc.userID, tc.isIntentToken)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
			}
			if len(repo.deletedFor) != 0 || len(repo.upserted) != 0 {
				t.Fatalf("repository must not be touched: %+v", repo)
			}
		})
	}
}

func TestMintIntentTokenWithoutSession(t *testing.T) {
	repo := &fakeIntentTokenRepo{}
	rec := mintIntentToken(t, repo, "logged-out-user", false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(repo.upserted) != 0 {
		t.Fatalf("no token may be stored without a session, got %d", len(repo.upserted))
	}
}

func TestMintIntentTokenDisabled(t *testing.T) {
	t.Setenv("DISABLE_INTENT_TOKENS", "true")

	repo := &fakeIntentTokenRepo{}
	rec := mintIntentToken(t, repo, "user-1", false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(repo.upserted) != 0 {
		t.Fatalf("no token may be stored while intent tokens are disabled, got %d", len(repo.upserted))
	}
}

func TestMintIntentTokenUsesSidSession(t *testing.T) {
	repo := &fakeIntentTokenRepo{}
	rec := serveAuthRoute(t, newFakeUserSessionRepo(), repo, "/auth/intent-token",
		apimw.AuthContext{UserID: "user-1", SessionID: 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(repo.upserted) != 1 || repo.upserted[0].SessionID == nil || *repo.upserted[0].SessionID != 1 {
		t.Fatalf("expected a token for session 1, got %+v", repo.upserted)
	}
}

func TestMintIntentTokenWithoutSidUsesNewestSession(t *testing.T) {
	repo := &fakeIntentTokenRepo{}
	rec := mintIntentToken(t, repo, "user-1", false)
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(repo.upserted) != 1 || repo.upserted[0].SessionID == nil || *repo.upserted[0].SessionID != 3 {
		t.Fatalf("expected a token for the newest session (3), got %+v", repo.upserted)
	}
}

func TestMintIntentTokenOtherUsersSid(t *testing.T) {
	repo := &fakeIntentTokenRepo{}
	rec := serveAuthRoute(t, newFakeUserSessionRepo(), repo, "/auth/intent-token",
		apimw.AuthContext{UserID: "user-1", SessionID: 2})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(repo.upserted) != 0 {
		t.Fatalf("no token may be stored for another user's session, got %+v", repo.upserted)
	}
}

func TestLogoutWithSidDeletesOnlyThatSession(t *testing.T) {
	sessions := newFakeUserSessionRepo()
	repo := &fakeIntentTokenRepo{}
	rec := serveAuthRoute(t, sessions, repo, "/auth/logout", apimw.AuthContext{UserID: "user-1", SessionID: 3})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(sessions.deletedIDs) != 1 || sessions.deletedIDs[0] != 3 || len(sessions.deletedFor) != 0 {
		t.Fatalf("expected only session 3 deleted: %+v", sessions)
	}
	if len(repo.deletedSessions) != 1 || repo.deletedSessions[0] != 3 || len(repo.deletedFor) != 0 {
		t.Fatalf("expected only session 3's intent token deleted: %+v", repo)
	}
}

func TestLogoutWithoutSidDeletesAllSessions(t *testing.T) {
	sessions := newFakeUserSessionRepo()
	repo := &fakeIntentTokenRepo{}
	rec := serveAuthRoute(t, sessions, repo, "/auth/logout", apimw.AuthContext{UserID: "user-1"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(sessions.deletedFor) != 1 || sessions.deletedFor[0] != "user-1" || len(sessions.deletedIDs) != 0 {
		t.Fatalf("expected all of user-1's sessions deleted: %+v", sessions)
	}
	if len(repo.deletedFor) != 1 || repo.deletedFor[0] != "user-1" || len(repo.deletedSessions) != 0 {
		t.Fatalf("expected all of user-1's intent tokens deleted: %+v", repo)
	}
}
