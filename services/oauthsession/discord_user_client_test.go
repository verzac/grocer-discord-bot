package oauthsession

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
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
)

// fakeSessionRepo serves FindByID (scoped to the user) and records UpdateSession; other methods are unused here.
type fakeSessionRepo struct {
	repositories.UserSessionRepository
	sessions       []models.UserSession
	lookups        int
	updatedDiscord []uint
}

func (f *fakeSessionRepo) WithContext(ctx context.Context) repositories.UserSessionRepository {
	return f
}

func (f *fakeSessionRepo) FindByID(ctx context.Context, id uint, discordUserID string) (*models.UserSession, error) {
	f.lookups++
	for _, s := range f.sessions {
		if s.ID == id && s.DiscordUserID == discordUserID {
			return &s, nil
		}
	}
	return nil, nil
}

func (f *fakeSessionRepo) UpdateSession(ctx context.Context, session *models.UserSession) error {
	f.updatedDiscord = append(f.updatedDiscord, session.ID)
	return nil
}

// newTestService returns a service whose Discord token endpoint answers each refresh token with the given status.
// Every stored access token is expired, so the session is refreshed. calls records the refresh tokens sent.
func newTestService(t *testing.T, statusByRefresh map[string]int) (*impl, *fakeSessionRepo, *[]string) {
	t.Helper()
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		rt := r.PostForm.Get("refresh_token")
		calls = append(calls, rt)
		status := statusByRefresh[rt]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusOK {
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "fresh-" + rt, "refresh_token": "next-" + rt, "token_type": "Bearer", "expires_in": 3600,
		})
	}))
	t.Cleanup(srv.Close)

	enc, err := auth.NewTokenEncryptor(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	encrypt := func(s string) string {
		v, err := enc.Encrypt(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	expired := time.Now().Add(-time.Hour)
	repo := &fakeSessionRepo{sessions: []models.UserSession{
		{ID: 1, DiscordUserID: "u1", EncryptedDiscordAccessToken: encrypt("access-1"), EncryptedDiscordRefreshToken: encrypt("refresh-1"), DiscordTokenExpiry: expired},
		{ID: 2, DiscordUserID: "u1"},
		{ID: 3, DiscordUserID: "u1", EncryptedDiscordAccessToken: encrypt("access-3"), EncryptedDiscordRefreshToken: encrypt("refresh-3"), DiscordTokenExpiry: expired},
		{ID: 4, DiscordUserID: "u2", EncryptedDiscordAccessToken: encrypt("access-4"), EncryptedDiscordRefreshToken: encrypt("refresh-4"), DiscordTokenExpiry: expired},
	}}
	svc := &impl{
		oauth: &auth.OAuthSetup{
			OAuth2: &oauth2.Config{
				ClientID: "id", ClientSecret: "secret",
				Endpoint: oauth2.Endpoint{TokenURL: srv.URL, AuthStyle: oauth2.AuthStyleInParams},
			},
			TokenEncryptor: enc,
		},
		repo: repo,
		log:  zap.NewNop(),
	}
	return svc, repo, &calls
}

func TestDiscordUserHTTPClientUsesOnlyTheGivenSession(t *testing.T) {
	svc, repo, calls := newTestService(t, map[string]int{"refresh-1": http.StatusOK, "refresh-3": http.StatusOK})
	client, err := svc.DiscordUserHTTPClient(context.Background(), "u1", 1)
	if err != nil || client == nil {
		t.Fatalf("expected a client for session 1, got %v", err)
	}
	if strings.Join(*calls, ",") != "refresh-1" {
		t.Fatalf("only session 1's token should be used, got %v", *calls)
	}
	if len(repo.updatedDiscord) != 1 || repo.updatedDiscord[0] != 1 {
		t.Fatalf("rotated tokens should be saved to session 1 only, got %v", repo.updatedDiscord)
	}
}

func TestDiscordUserHTTPClientNoSessionID(t *testing.T) {
	svc, repo, calls := newTestService(t, nil)
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1", 0)
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
	if repo.lookups != 0 || len(*calls) != 0 {
		t.Fatalf("no session should be read without a session ID: lookups=%d calls=%v", repo.lookups, *calls)
	}
}

func TestDiscordUserHTTPClientOtherUsersSession(t *testing.T) {
	svc, _, calls := newTestService(t, map[string]int{"refresh-4": http.StatusOK})
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1", 4)
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("another user's token must not be used, got %v", *calls)
	}
}

func TestDiscordUserHTTPClientSessionWithoutDiscordToken(t *testing.T) {
	svc, _, _ := newTestService(t, nil)
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1", 2)
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestDiscordUserHTTPClientRefreshRejectedDoesNotTryOtherSessions(t *testing.T) {
	svc, repo, calls := newTestService(t, map[string]int{"refresh-3": http.StatusBadRequest, "refresh-1": http.StatusOK})
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1", 3)
	if !errors.Is(err, ErrDiscordTokenInvalid) {
		t.Fatalf("expected ErrDiscordTokenInvalid, got %v", err)
	}
	if strings.Join(*calls, ",") != "refresh-3" {
		t.Fatalf("only session 3's token should be tried, got %v", *calls)
	}
	if len(repo.updatedDiscord) != 0 {
		t.Fatalf("nothing should be saved, got %v", repo.updatedDiscord)
	}
}

func TestDiscordUserHTTPClientDecryptError(t *testing.T) {
	svc, repo, calls := newTestService(t, map[string]int{"refresh-1": http.StatusOK})
	repo.sessions[0].EncryptedDiscordAccessToken = "not-valid-ciphertext"
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1", 1)
	var httpErr *echo.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != http.StatusInternalServerError {
		t.Fatalf("expected a 500, got %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("no token request expected, got %v", *calls)
	}
}
