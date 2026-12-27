package oauthsession

import (
	"context"
	"errors"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/verzac/grocer-discord-bot/models"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
)

// DiscordUserHTTPClient returns an HTTP client that sends requests with the user's Discord OAuth access token.
// It uses the newest session with a stored Discord token. When Discord rejects that session's refresh token, it
// tries the user's older sessions. It refreshes the token via oauth2.TokenSource when needed and best-effort
// persists rotated tokens to that session's row.
func (s *impl) DiscordUserHTTPClient(ctx context.Context, discordUserID string) (*http.Client, error) {
	sessions, err := s.repo.WithContext(ctx).ListByDiscordUserID(ctx, discordUserID)
	if err != nil {
		s.log.Error("load user sessions for discord oauth", zap.Error(err))
		return nil, echo.NewHTTPError(500, "Cannot load session.")
	}
	tried := false
	for i := range sessions {
		sess := &sessions[i]
		if sess.EncryptedDiscordAccessToken == "" {
			continue
		}
		tried = true
		client, err := s.clientForSession(ctx, sess)
		if err == nil {
			return client, nil
		}
		if !isRefreshRejected(err) {
			if errors.Is(err, errDecrypt) {
				return nil, echo.NewHTTPError(500, "Cannot load session.")
			}
			s.log.Warn("discord token refresh or validate failed", zap.Error(err))
			return nil, ErrDiscordTokenInvalid
		}
		s.log.Warn("discord rejected refresh token; trying older session", zap.Uint("sessionID", sess.ID), zap.Error(err))
	}
	if !tried {
		return nil, ErrSessionNotFound
	}
	return nil, ErrDiscordTokenInvalid
}

var errDecrypt = errors.New("decrypt discord token")

func (s *impl) clientForSession(ctx context.Context, sess *models.UserSession) (*http.Client, error) {
	accessPlain, err := s.oauth.TokenEncryptor.Decrypt(sess.EncryptedDiscordAccessToken)
	if err != nil {
		s.log.Error("decrypt discord access token", zap.Error(err))
		return nil, errDecrypt
	}
	var refreshPlain string
	if sess.EncryptedDiscordRefreshToken != "" {
		refreshPlain, err = s.oauth.TokenEncryptor.Decrypt(sess.EncryptedDiscordRefreshToken)
		if err != nil {
			s.log.Error("decrypt discord refresh token", zap.Error(err))
			return nil, errDecrypt
		}
	}

	stored := &oauth2.Token{
		AccessToken:  accessPlain,
		RefreshToken: refreshPlain,
		Expiry:       sess.DiscordTokenExpiry,
	}
	ts := s.oauth.OAuth2.TokenSource(ctx, stored)
	fresh, err := ts.Token()
	if err != nil {
		return nil, err
	}

	s.persistRotatedTokens(ctx, sess, accessPlain, refreshPlain, fresh)

	return s.oauth.OAuth2.Client(ctx, fresh), nil
}

// isRefreshRejected reports whether Discord's token endpoint rejected the refresh token (400 or 401), as opposed
// to a transient failure (5xx, 429, network) that would fail the same way for every session.
func isRefreshRejected(err error) bool {
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) || re.Response == nil {
		return false
	}
	return re.Response.StatusCode == http.StatusBadRequest || re.Response.StatusCode == http.StatusUnauthorized
}

// persistRotatedTokens writes only the Discord token columns, so it cannot undo a refresh token rotation made
// concurrently by the session's own device.
func (s *impl) persistRotatedTokens(ctx context.Context, sess *models.UserSession, accessPlain, refreshPlain string, fresh *oauth2.Token) {
	if fresh.AccessToken == accessPlain && fresh.RefreshToken == refreshPlain {
		return
	}
	encAccess, encErr := s.oauth.TokenEncryptor.Encrypt(fresh.AccessToken)
	if encErr != nil {
		s.log.Error("encrypt rotated discord access token", zap.Error(encErr))
		return
	}
	encRefresh := sess.EncryptedDiscordRefreshToken
	if fresh.RefreshToken != "" {
		var refErr error
		encRefresh, refErr = s.oauth.TokenEncryptor.Encrypt(fresh.RefreshToken)
		if refErr != nil {
			s.log.Error("encrypt rotated discord refresh token", zap.Error(refErr))
			return
		}
	}
	expiry := sess.DiscordTokenExpiry
	if !fresh.Expiry.IsZero() {
		expiry = fresh.Expiry
	}
	if upErr := s.repo.WithContext(ctx).UpdateDiscordTokens(ctx, sess.ID, encAccess, encRefresh, expiry); upErr != nil {
		s.log.Warn("persist rotated discord tokens", zap.Error(upErr))
	}
}
