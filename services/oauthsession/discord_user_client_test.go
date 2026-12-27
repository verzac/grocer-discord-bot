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

// fakeSessionRepo serves ListByDiscordUserID and records UpdateDiscordTokens; other methods are unused here.
type fakeSessionRepo struct {
	repositories.UserSessionRepository
	sessions       []models.UserSession
	updatedDiscord []uint
}

func (f *fakeSessionRepo) WithContext(ctx context.Context) repositories.UserSessionRepository {
	return f
}

func (f *fakeSessionRepo) ListByDiscordUserID(ctx context.Context, discordUserID string) ([]models.UserSession, error) {
	return f.sessions, nil
}

func (f *fakeSessionRepo) UpdateDiscordTokens(ctx context.Context, id uint, encAccess, encRefresh string, expiry time.Time) error {
	f.updatedDiscord = append(f.updatedDiscord, id)
	return nil
}

// newTestService returns a service whose Discord token endpoint answers each refresh token with the given status.
// Every stored access token is expired, so each session is refreshed. calls records the refresh tokens sent.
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
	repo := &fakeSessionRepo{sessions: []models.UserSession{ // newest first, as ListByDiscordUserID returns them
		{ID: 3, EncryptedDiscordAccessToken: encrypt("access-3"), EncryptedDiscordRefreshToken: encrypt("refresh-3"), DiscordTokenExpiry: expired},
		{ID: 2},
		{ID: 1, EncryptedDiscordAccessToken: encrypt("access-1"), EncryptedDiscordRefreshToken: encrypt("refresh-1"), DiscordTokenExpiry: expired},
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

func TestDiscordUserHTTPClientFallsBackWhenRefreshRejected(t *testing.T) {
	svc, repo, calls := newTestService(t, map[string]int{"refresh-3": http.StatusBadRequest, "refresh-1": http.StatusOK})
	client, err := svc.DiscordUserHTTPClient(context.Background(), "u1")
	if err != nil || client == nil {
		t.Fatalf("expected a client from the older session, got %v", err)
	}
	if strings.Join(*calls, ",") != "refresh-3,refresh-1" {
		t.Fatalf("expected the newest session first, then the older one; got %v", *calls)
	}
	if len(repo.updatedDiscord) != 1 || repo.updatedDiscord[0] != 1 {
		t.Fatalf("rotated tokens should be saved to session 1 only, got %v", repo.updatedDiscord)
	}
}

func TestDiscordUserHTTPClientTransientErrorDoesNotFallBack(t *testing.T) {
	svc, repo, calls := newTestService(t, map[string]int{"refresh-3": http.StatusInternalServerError, "refresh-1": http.StatusOK})
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1")
	if !errors.Is(err, ErrDiscordTokenInvalid) {
		t.Fatalf("expected ErrDiscordTokenInvalid, got %v", err)
	}
	if strings.Join(*calls, ",") != "refresh-3" {
		t.Fatalf("a transient error must not try older sessions; got %v", *calls)
	}
	if len(repo.updatedDiscord) != 0 {
		t.Fatalf("nothing should be saved, got %v", repo.updatedDiscord)
	}
}

func TestDiscordUserHTTPClientAllRejected(t *testing.T) {
	svc, _, calls := newTestService(t, map[string]int{"refresh-3": http.StatusUnauthorized, "refresh-1": http.StatusBadRequest})
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1")
	if !errors.Is(err, ErrDiscordTokenInvalid) {
		t.Fatalf("expected ErrDiscordTokenInvalid, got %v", err)
	}
	if len(*calls) != 2 {
		t.Fatalf("expected both sessions tried, got %v", *calls)
	}
}

func TestDiscordUserHTTPClientNoSessions(t *testing.T) {
	svc, repo, _ := newTestService(t, nil)
	repo.sessions = []models.UserSession{{ID: 2}}
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1")
	if !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound, got %v", err)
	}
}

func TestDiscordUserHTTPClientDecryptErrorDoesNotFallBack(t *testing.T) {
	svc, repo, calls := newTestService(t, map[string]int{"refresh-1": http.StatusOK})
	repo.sessions[0].EncryptedDiscordAccessToken = "not-valid-ciphertext"
	_, err := svc.DiscordUserHTTPClient(context.Background(), "u1")
	var httpErr *echo.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != http.StatusInternalServerError {
		t.Fatalf("expected a 500, got %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a decrypt error must not try older sessions; got %v", *calls)
	}
}
