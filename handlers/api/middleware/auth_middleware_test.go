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
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/verzac/grocer-discord-bot/auth"
	"github.com/verzac/grocer-discord-bot/dto"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/monitoring/groprometheus"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/guilds"
	"go.uber.org/zap"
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

func (f *fakeIntentTokenRepo) DeleteBySessionID(ctx context.Context, sessionID uint, discordUserID string) error {
	return errors.New("not implemented")
}

func (f *fakeIntentTokenRepo) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	return errors.New("not implemented")
}

const (
	validIntentToken     = "gbi_valid"
	expiredIntentToken   = "gbi_expired"
	sessionlessIntentTok = "gbi_sessionless"
)

func newFakeIntentTokenRepo() *fakeIntentTokenRepo {
	return &fakeIntentTokenRepo{byHash: map[string]*models.IntentToken{
		auth.HashIntentToken(validIntentToken): {
			ID: 1, DiscordUserID: "user-1", SessionID: uintPtr(5), ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
		auth.HashIntentToken(sessionlessIntentTok): {
			ID: 3, DiscordUserID: "user-1", ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
		auth.HashIntentToken(expiredIntentToken): {
			ID: 2, DiscordUserID: "user-2", ExpiresAt: time.Now().UTC().Add(-time.Second),
		},
	}}
}

func uintPtr(v uint) *uint { return &v }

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
func runAuth(t *testing.T, repo *fakeIntentTokenRepo, method, path, authHeader string, guildID ...string) (status int, nextCalled bool) {
	t.Helper()
	e := echo.New()
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if len(guildID) > 0 {
		req.Header.Set(HeaderXGuildID, guildID[0])
	}
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	h := AuthMiddleware(nil, repo, zap.NewNop(), "test")(func(c echo.Context) error {
		nextCalled = true
		return c.NoContent(http.StatusOK)
	})
	err := h(c)
	if err == nil {
		return rec.Code, nextCalled
	}
	var httpErr *echo.HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("unexpected non-HTTP error: %v", err)
	}
	return httpErr.Code, nextCalled
}

// authCount reads grocer_bot_api_auth_total for one label pair. The counter is package-global, so tests compare
// values before and after a request.
func authCount(method, result string) float64 {
	return testutil.ToFloat64(groprometheus.APIAuthCounter().WithLabelValues(method, result))
}

func assertAuthCountDelta(t *testing.T, method, result string, before, want float64) {
	t.Helper()
	if got := authCount(method, result) - before; got != want {
		t.Fatalf("grocer_bot_api_auth_total{method=%q,result=%q} increased by %v, want %v", method, result, got, want)
	}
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
			before := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultRouteForbidden)
			status, nextCalled := runAuth(t, repo, tc.method, tc.path, "Bearer "+validIntentToken)
			if status != http.StatusForbidden || nextCalled {
				t.Fatalf("got status %d nextCalled=%v, want 403 without next", status, nextCalled)
			}
			if repo.lookups != 0 {
				t.Fatalf("token should not be looked up for a disallowed route")
			}
			assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultRouteForbidden, before, 1)
		})
	}
}

func TestIntentTokenUnknownOrExpired(t *testing.T) {
	cases := []struct{ token, result string }{
		{"gbi_garbage", groprometheus.AuthResultInvalid},
		{expiredIntentToken, groprometheus.AuthResultExpired},
	}
	for _, tc := range cases {
		t.Run(tc.token, func(t *testing.T) {
			repo := newFakeIntentTokenRepo()
			before := authCount(groprometheus.AuthMethodIntentToken, tc.result)
			status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+tc.token)
			if status != http.StatusUnauthorized || nextCalled {
				t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
			}
			assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, tc.result, before, 1)
		})
	}
}

func TestIntentTokenValidRunsGuildCheck(t *testing.T) {
	repo := newFakeIntentTokenRepo()
	before := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultGuildMissing)
	// No X-Guild-ID: the shared guild check runs and rejects with 400, the same as the JWT path.
	status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
	if status != http.StatusBadRequest || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 400 without next", status, nextCalled)
	}
	if repo.lookups != 1 {
		t.Fatalf("expected one token lookup, got %d", repo.lookups)
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultGuildMissing, before, 1)
}

// fakeGuildsService tracks bot servers for real, stubs the user's servers, and records the session IDs it gets.
type fakeGuildsService struct {
	guilds.GuildsServiceImpl
	sessionIDs []uint
}

func (f *fakeGuildsService) GetUserGuilds(ctx context.Context, userID string, sessionID uint) ([]dto.UserGuild, error) {
	f.sessionIDs = append(f.sessionIDs, sessionID)
	return []dto.UserGuild{{ID: "1"}, {ID: "2"}}, nil
}

func TestBearerGuildCheckBotMembership(t *testing.T) {
	jwtToken, err := auth.DefaultJWTIssuer.Issue(context.Background(), "user-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	ready := &discordgo.Ready{Guilds: []*discordgo.Guild{{ID: "1", Unavailable: true}}}
	cases := []struct {
		name    string
		ready   *discordgo.Ready
		guildID string
		status  int
		result  string
	}{
		{"not ready", nil, "1", http.StatusServiceUnavailable, groprometheus.AuthResultBotNotReady},
		{"bot in guild", ready, "1", http.StatusOK, groprometheus.AuthResultOK},
		{"bot not in guild", ready, "2", http.StatusForbidden, groprometheus.AuthResultGuildDenied},
	}
	tokens := map[string]string{
		groprometheus.AuthMethodJWT:         jwtToken,
		groprometheus.AuthMethodIntentToken: validIntentToken,
	}
	for _, tc := range cases {
		for method, token := range tokens {
			t.Run(tc.name+" "+method, func(t *testing.T) {
				svc := &fakeGuildsService{}
				if tc.ready != nil {
					svc.ApplyReady(tc.ready)
				}
				guilds.Service = svc
				t.Cleanup(func() { guilds.Service = nil })

				before := authCount(method, tc.result)
				status, nextCalled := runAuth(t, newFakeIntentTokenRepo(), http.MethodPost, "/groceries", "Bearer "+token, tc.guildID)
				if status != tc.status || nextCalled != (tc.status == http.StatusOK) {
					t.Fatalf("got status %d nextCalled=%v, want %d", status, nextCalled, tc.status)
				}
				assertAuthCountDelta(t, method, tc.result, before, 1)
			})
		}
	}
}

func TestAuthPathExemptions(t *testing.T) {
	repo := newFakeIntentTokenRepo()
	before := authCount(groprometheus.AuthMethodUnknown, groprometheus.AuthResultMissing)
	for _, path := range []string{"/auth/intent-token", "/auth/logout"} {
		status, nextCalled := runAuth(t, repo, http.MethodPost, path, "")
		if status != http.StatusUnauthorized || nextCalled {
			t.Fatalf("%s: got status %d nextCalled=%v, want 401 without next", path, status, nextCalled)
		}
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodUnknown, groprometheus.AuthResultMissing, before, 2)

	before = authCount(groprometheus.AuthMethodUnknown, groprometheus.AuthResultMissing)
	for _, path := range []string{"/auth/token", "/auth/refresh"} {
		status, nextCalled := runAuth(t, repo, http.MethodPost, path, "")
		if status != http.StatusOK || !nextCalled {
			t.Fatalf("%s: got status %d nextCalled=%v, want pass-through", path, status, nextCalled)
		}
	}
	// Paths exempt from auth are not counted.
	assertAuthCountDelta(t, groprometheus.AuthMethodUnknown, groprometheus.AuthResultMissing, before, 0)
}

func TestJWTExpiredCountsAsExpired(t *testing.T) {
	claims := auth.UserJWTClaims{RegisteredClaims: jwt.RegisteredClaims{
		Subject:   "user-1",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
	}}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}

	before := authCount(groprometheus.AuthMethodJWT, groprometheus.AuthResultExpired)
	status, nextCalled := runAuth(t, newFakeIntentTokenRepo(), http.MethodGet, "/grocery-lists", "Bearer "+token)
	if status != http.StatusUnauthorized || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodJWT, groprometheus.AuthResultExpired, before, 1)
}

func TestIntentTokenWithoutSessionRejected(t *testing.T) {
	svc := &fakeGuildsService{}
	svc.ApplyReady(&discordgo.Ready{Guilds: []*discordgo.Guild{{ID: "1", Unavailable: true}}})
	guilds.Service = svc
	t.Cleanup(func() { guilds.Service = nil })

	before := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultInvalid)
	status, nextCalled := runAuth(t, newFakeIntentTokenRepo(), http.MethodPost, "/groceries", "Bearer "+sessionlessIntentTok, "1")
	if status != http.StatusUnauthorized || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
	}
	if len(svc.sessionIDs) != 0 {
		t.Fatalf("guild check should not run, got %v", svc.sessionIDs)
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultInvalid, before, 1)
}

func TestBearerJWTWithoutSidRejected(t *testing.T) {
	now := time.Now()
	claims := auth.UserJWTClaims{RegisteredClaims: jwt.RegisteredClaims{
		Subject:   "user-1",
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
	}}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte("test-signing-key"))
	if err != nil {
		t.Fatal(err)
	}

	before := authCount(groprometheus.AuthMethodJWT, groprometheus.AuthResultInvalid)
	for _, path := range []string{"/auth/logout", "/groceries"} {
		status, nextCalled := runAuth(t, newFakeIntentTokenRepo(), http.MethodPost, path, "Bearer "+token, "1")
		if status != http.StatusUnauthorized || nextCalled {
			t.Fatalf("%s: got status %d nextCalled=%v, want 401 without next", path, status, nextCalled)
		}
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodJWT, groprometheus.AuthResultInvalid, before, 2)
}

func TestGuildCheckResult(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"not a member", errIncorrectToken, groprometheus.AuthResultGuildDenied},
		{"bot not ready", guilds.ErrBotGuildsNotReady, groprometheus.AuthResultBotNotReady},
		{"no guild header", echo.NewHTTPError(http.StatusBadRequest, "X-Guild-ID header is required."), groprometheus.AuthResultGuildMissing},
		{"discord session invalid", echo.NewHTTPError(http.StatusUnauthorized, "Discord session expired"), groprometheus.AuthResultDiscordSessionInvalid},
		{"discord rate limited", echo.NewHTTPError(http.StatusTooManyRequests, "Discord rate limit exceeded"), groprometheus.AuthResultDiscordRateLimited},
		{"discord unreachable", echo.NewHTTPError(http.StatusBadGateway, "Could not reach Discord."), groprometheus.AuthResultError},
		{"non-HTTP error", errors.New("boom"), groprometheus.AuthResultError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := guildCheckResult(tc.err); got != tc.want {
				t.Fatalf("guildCheckResult(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestIntentTokenWithoutOAuthSetup(t *testing.T) {
	issuer := auth.DefaultJWTIssuer
	auth.DefaultJWTIssuer = nil
	t.Cleanup(func() { auth.DefaultJWTIssuer = issuer })

	repo := newFakeIntentTokenRepo()
	before := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultUnavailable)
	status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
	if status != http.StatusUnauthorized || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
	}
	if repo.lookups != 0 {
		t.Fatalf("token should not be looked up without OAuth setup")
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultUnavailable, before, 1)
}

func TestInvalidIntentTokensAreRateLimited(t *testing.T) {
	repo := newFakeIntentTokenRepo()
	e := echo.New()
	h := AuthMiddleware(nil, repo, zap.NewNop(), "test")(func(c echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	const requests = 40
	limited := 0
	limitedBefore := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultRateLimited)
	invalidBefore := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultInvalid)
	for i := 0; i < requests; i++ {
		req := httptest.NewRequest(http.MethodPost, "/groceries", nil)
		req.Header.Set("Authorization", "Bearer gbi_garbage")
		rec := httptest.NewRecorder()
		err := h(e.NewContext(req, rec))
		// Echo's rate limiter writes its 429 through c.Error and returns nil.
		code := rec.Code
		var httpErr *echo.HTTPError
		if errors.As(err, &httpErr) {
			code = httpErr.Code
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
	assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultRateLimited, limitedBefore, float64(limited))
	assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultInvalid, invalidBefore, float64(repo.lookups))
}

func TestIntentTokensDisabled(t *testing.T) {
	t.Setenv("DISABLE_INTENT_TOKENS", "true")

	repo := newFakeIntentTokenRepo()
	before := authCount(groprometheus.AuthMethodIntentToken, groprometheus.AuthResultDisabled)
	status, nextCalled := runAuth(t, repo, http.MethodPost, "/groceries", "Bearer "+validIntentToken)
	if status != http.StatusUnauthorized || nextCalled {
		t.Fatalf("got status %d nextCalled=%v, want 401 without next", status, nextCalled)
	}
	if repo.lookups != 0 {
		t.Fatalf("token should not be looked up while intent tokens are disabled")
	}
	assertAuthCountDelta(t, groprometheus.AuthMethodIntentToken, groprometheus.AuthResultDisabled, before, 1)

	status, _ = runAuth(t, repo, http.MethodGet, "/grocery-lists", "Bearer "+validIntentToken)
	if status != http.StatusForbidden {
		t.Fatalf("disallowed routes should still return 403, got %d", status)
	}
}

func TestBearerSessionIDFromSidClaim(t *testing.T) {
	svc := &fakeGuildsService{}
	svc.ApplyReady(&discordgo.Ready{Guilds: []*discordgo.Guild{{ID: "1", Unavailable: true}}})
	guilds.Service = svc
	t.Cleanup(func() { guilds.Service = nil })

	// /auth/logout skips the guild check; POST /groceries runs it. Both build the AuthContext separately.
	for _, tc := range []struct {
		path string
		sid  uint
	}{{"/auth/logout", 7}, {"/groceries", 7}} {
		sid := tc.sid
		token, err := auth.DefaultJWTIssuer.Issue(context.Background(), "user-1", sid)
		if err != nil {
			t.Fatal(err)
		}
		e := echo.New()
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(HeaderXGuildID, "1")
		c := e.NewContext(req, httptest.NewRecorder())
		var got *AuthContext
		h := AuthMiddleware(nil, newFakeIntentTokenRepo(), zap.NewNop(), "test")(func(c echo.Context) error {
			got = c.(*AuthContext)
			return nil
		})
		if err := h(c); err != nil {
			t.Fatalf("%s sid %d: %v", tc.path, sid, err)
		}
		if got == nil || got.UserID != "user-1" || got.SessionID != sid {
			t.Fatalf("%s sid %d: unexpected auth context %+v", tc.path, sid, got)
		}
	}
}

func TestGuildCheckUsesCallersSession(t *testing.T) {
	jwtWithSid, err := auth.DefaultJWTIssuer.Issue(context.Background(), "user-1", 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		token string
		want  uint
	}{
		{"jwt sid", jwtWithSid, 7},
		{"intent token session", validIntentToken, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeGuildsService{}
			svc.ApplyReady(&discordgo.Ready{Guilds: []*discordgo.Guild{{ID: "1", Unavailable: true}}})
			guilds.Service = svc
			t.Cleanup(func() { guilds.Service = nil })

			status, _ := runAuth(t, newFakeIntentTokenRepo(), http.MethodPost, "/groceries", "Bearer "+tc.token, "1")
			if status != http.StatusOK {
				t.Fatalf("got status %d", status)
			}
			if len(svc.sessionIDs) != 1 || svc.sessionIDs[0] != tc.want {
				t.Fatalf("GetUserGuilds should get session %d, got %v", tc.want, svc.sessionIDs)
			}
		})
	}
}
