package routeauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	deletedSessions []string // "sessionID/discordUserID"
	upserted        []*models.IntentToken
	onUpsert        func()
}

var _ repositories.IntentTokenRepository = &fakeIntentTokenRepo{}

func (f *fakeIntentTokenRepo) Upsert(ctx context.Context, token *models.IntentToken) error {
	f.upserted = append(f.upserted, token)
	if f.onUpsert != nil {
		f.onUpsert()
	}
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
	f.deletedSessions = append(f.deletedSessions, fmt.Sprintf("%d/%s", sessionID, discordUserID))
	return nil
}

func (f *fakeIntentTokenRepo) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	return nil
}

// fakeUserSessionRepo holds sessions ordered oldest first.
type fakeUserSessionRepo struct {
	sessions          []models.UserSession
	deletedIDs        []string // "id/discordUserID"
	deletedFor        []string
	refreshUpdates    []uint
	deletedExpiredFor []string
}

var _ repositories.UserSessionRepository = &fakeUserSessionRepo{}

// newFakeUserSessionRepo: user-1 has sessions 1 and 3 (3 is newest), user-2 has session 2, the demo user has 4.
// Session n's refresh token hashes to auth.HashRefreshToken("refresh-n").
func newFakeUserSessionRepo() *fakeUserSessionRepo {
	exp := time.Now().UTC().Add(time.Hour)
	sess := func(id uint, userID string) models.UserSession {
		return models.UserSession{ID: id, DiscordUserID: userID, RefreshTokenHash: auth.HashRefreshToken(fmt.Sprintf("refresh-%d", id)), RefreshTokenExpiry: exp}
	}
	return &fakeUserSessionRepo{sessions: []models.UserSession{
		sess(1, "user-1"), sess(2, "user-2"), sess(3, "user-1"), sess(4, demoUserID),
	}}
}

func (f *fakeUserSessionRepo) remove(id uint) {
	for i, s := range f.sessions {
		if s.ID == id {
			f.sessions = append(f.sessions[:i], f.sessions[i+1:]...)
			return
		}
	}
}

func (f *fakeUserSessionRepo) WithContext(ctx context.Context) repositories.UserSessionRepository {
	return f
}

func (f *fakeUserSessionRepo) CreateSession(ctx context.Context, session *models.UserSession) error {
	return errors.New("not implemented")
}

func (f *fakeUserSessionRepo) FindByRefreshTokenHash(ctx context.Context, hash string) (*models.UserSession, error) {
	for _, s := range f.sessions {
		if s.RefreshTokenHash == hash {
			return &s, nil
		}
	}
	return nil, nil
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

func (f *fakeUserSessionRepo) UpdateRefreshToken(ctx context.Context, id uint, hash string, expiry time.Time) (bool, error) {
	f.refreshUpdates = append(f.refreshUpdates, id)
	for i := range f.sessions {
		if f.sessions[i].ID == id {
			f.sessions[i].RefreshTokenHash = hash
			f.sessions[i].RefreshTokenExpiry = expiry
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeUserSessionRepo) UpdateDiscordTokens(ctx context.Context, id uint, encAccess, encRefresh string, expiry time.Time) error {
	return errors.New("not implemented")
}

func (f *fakeUserSessionRepo) DeleteByID(ctx context.Context, id uint, discordUserID string) error {
	f.deletedIDs = append(f.deletedIDs, fmt.Sprintf("%d/%s", id, discordUserID))
	for _, s := range f.sessions {
		if s.ID == id && s.DiscordUserID == discordUserID {
			f.remove(id)
			break
		}
	}
	return nil
}

func (f *fakeUserSessionRepo) DeleteByDiscordUserID(ctx context.Context, discordUserID string) error {
	f.deletedFor = append(f.deletedFor, discordUserID)
	return nil
}

func (f *fakeUserSessionRepo) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	f.deletedExpiredFor = append(f.deletedExpiredFor, discordUserID)
	return nil
}

const demoUserID = "demo-user"

// serveAuthRoute calls an /auth route with an AuthContext built from authCtx, standing in for AuthMiddleware.
func serveAuthRoute(t *testing.T, sessions *fakeUserSessionRepo, repo *fakeIntentTokenRepo, path string, authCtx apimw.AuthContext) *httptest.ResponseRecorder {
	return serveAuthRouteWithBody(t, sessions, repo, path, authCtx, "")
}

func serveAuthRouteWithBody(t *testing.T, sessions *fakeUserSessionRepo, repo *fakeIntentTokenRepo, path string, authCtx apimw.AuthContext, body string) *httptest.ResponseRecorder {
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
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	e.ServeHTTP(rec, req)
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
	if len(sessions.deletedIDs) != 1 || sessions.deletedIDs[0] != "3/user-1" || len(sessions.deletedFor) != 0 {
		t.Fatalf("expected only session 3 deleted: %+v", sessions)
	}
	if len(repo.deletedSessions) != 1 || repo.deletedSessions[0] != "3/user-1" || len(repo.deletedFor) != 0 {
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

func TestMintIntentTokenLogoutDuringMint(t *testing.T) {
	sessions := newFakeUserSessionRepo()
	repo := &fakeIntentTokenRepo{}
	// Logout of session 1 lands between the session lookup and the upsert.
	repo.onUpsert = func() { sessions.remove(1) }
	rec := serveAuthRoute(t, sessions, repo, "/auth/intent-token", apimw.AuthContext{UserID: "user-1", SessionID: 1})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if len(repo.deletedSessions) != 1 || repo.deletedSessions[0] != "1/user-1" {
		t.Fatalf("the token of the logged-out session must be deleted, got %v", repo.deletedSessions)
	}
}

func withTestJWTIssuer(t *testing.T) *auth.JWTIssuer {
	t.Helper()
	issuer, err := auth.NewJWTIssuer([]byte("routeauth-test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	prev := auth.DefaultJWTIssuer
	auth.DefaultJWTIssuer = issuer
	t.Cleanup(func() { auth.DefaultJWTIssuer = prev })
	return issuer
}

func TestRefreshIssuesSidAndRotatesOnlyThatSession(t *testing.T) {
	issuer := withTestJWTIssuer(t)
	sessions := newFakeUserSessionRepo()
	rec := serveAuthRouteWithBody(t, sessions, &fakeIntentTokenRepo{}, "/auth/refresh", apimw.AuthContext{}, `{"refresh_token":"refresh-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	var body refreshTokenResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	info, err := issuer.Verify(context.Background(), body.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if info.DiscordUserID != "user-1" || info.SessionID != 1 {
		t.Fatalf("access token should name user-1's session 1, got %+v", info)
	}
	if len(sessions.refreshUpdates) != 1 || sessions.refreshUpdates[0] != 1 {
		t.Fatalf("only session 1 should be rotated, got %v", sessions.refreshUpdates)
	}
	// The other device's session still refreshes with its own token.
	rec = serveAuthRouteWithBody(t, sessions, &fakeIntentTokenRepo{}, "/auth/refresh", apimw.AuthContext{}, `{"refresh_token":"refresh-3"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("session 3 refresh: got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRefreshAfterSessionDeletedReturns401(t *testing.T) {
	withTestJWTIssuer(t)
	sessions := newFakeUserSessionRepo()
	// Stand in for a logout that lands after the refresh found the session: the update finds no row.
	sessions.remove(1)
	sessionsLookup := &refreshRaceRepo{fakeUserSessionRepo: sessions, found: models.UserSession{ID: 1, DiscordUserID: "user-1", RefreshTokenExpiry: time.Now().UTC().Add(time.Hour)}}
	e := echo.New()
	Register(e, zap.NewNop(), &auth.OAuthSetup{}, sessionsLookup, &fakeIntentTokenRepo{})
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"refresh-1"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
}

// refreshRaceRepo returns a session from FindByRefreshTokenHash that the underlying fake no longer holds.
type refreshRaceRepo struct {
	*fakeUserSessionRepo
	found models.UserSession
}

func (r *refreshRaceRepo) WithContext(ctx context.Context) repositories.UserSessionRepository {
	return r
}

func (r *refreshRaceRepo) FindByRefreshTokenHash(ctx context.Context, hash string) (*models.UserSession, error) {
	s := r.found
	return &s, nil
}
