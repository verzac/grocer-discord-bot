package middleware

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/verzac/grocer-discord-bot/auth"
	"github.com/verzac/grocer-discord-bot/config"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/monitoring/groprometheus"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/guilds"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
)

const (
	// HeaderXGuildID selects the target guild for Bearer-authenticated requests (see SPEC-001).
	HeaderXGuildID = "X-Guild-ID"
)

type AuthContext struct {
	echo.Context
	// UserID is set for Bearer auth (JWT sub); empty for Basic auth.
	UserID  string
	GuildID string
	// SessionID is the user_sessions row named by the JWT's sid claim; 0 for Basic auth, intent tokens and JWTs without sid.
	SessionID uint
	// IsIntentToken is true when the request authenticated with a "gbi_" intent token.
	IsIntentToken bool
}

const (
	CtxKeyIdentifier = "sub"
)

var (
	errIncorrectToken             = echo.NewHTTPError(403, "Forbidden.")
	errInvalidToken               = echo.NewHTTPError(401, "Invalid token.")
	bearerPathSkipGuildIDCheckMap = map[string]bool{
		"/guilds":            false,
		"/auth/logout":       false,
		"/auth/intent-token": false,
	}
	// authPathsRequiringAuth lists /auth/* paths that are not exempt from authentication.
	authPathsRequiringAuth = map[string]bool{
		"/auth/logout":       true,
		"/auth/intent-token": true,
	}
	// intentTokenAllowedRoutes lists the method+path pairs an intent token may call.
	intentTokenAllowedRoutes = map[string]bool{
		http.MethodPost + " /groceries": true,
	}
	skipAuthForPathsMap = map[string]bool{
		"/metrics": true, // prometheus metrics endpoint
	}
)

func AuthMiddleware(apiKeyRepo repositories.ApiClientRepository, intentTokenRepo repositories.IntentTokenRepository, logger *zap.Logger, grobotVersion string) echo.MiddlewareFunc {
	logger = logger.Named("middleware.auth")
	rateLimiterStore := middleware.NewRateLimiterMemoryStoreWithConfig(
		middleware.RateLimiterMemoryStoreConfig{Rate: 10, Burst: 0, ExpiresIn: 30 * time.Second},
	)
	rateLimitCfg := middleware.RateLimiterConfig{
		IdentifierExtractor: func(c echo.Context) (string, error) {
			if clientID, ok := c.Get(CtxKeyIdentifier).(string); ok {
				return clientID, nil
			}
			return c.RealIP(), nil
		},
		Store: rateLimiterStore,
	}
	if grobotVersion == config.GrobotVersionLocal {
		rateLimitCfg.Skipper = func(c echo.Context) bool { return true }
	}
	rateLimitMiddleware := middleware.RateLimiterWithConfig(rateLimitCfg)

	// rateLimitMiddlewareWithMetrics wraps rateLimitMiddleware and counts a rejection for method when the limiter
	// stops the request before next runs. Nested uses count once: the outer one sees next as having run. The limiter
	// also skips next when the identifier extractor errors; the current extractor never does.
	rateLimitMiddlewareWithMetrics := func(method string) echo.MiddlewareFunc {
		return func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				ran := false
				err := rateLimitMiddleware(func(c echo.Context) error {
					ran = true
					return next(c)
				})(c)
				if !ran {
					groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultRateLimited)
				}
				return err
			}
		}
	}

	// verifyBearerGuild resolves X-Guild-ID and checks that both the user and the bot are in that guild.
	// logPrefix identifies the credential type in debug logs.
	verifyBearerGuild := func(c echo.Context, discordUserID string, sessionID uint, logPrefix string) (string, error) {
		guildID := strings.TrimSpace(c.Request().Header.Get(HeaderXGuildID))
		if guildID == "" {
			return "", echo.NewHTTPError(400, "X-Guild-ID header is required.")
		}

		// is the user in the guild?
		userGuilds, err := guilds.Service.GetUserGuilds(c.Request().Context(), discordUserID, sessionID)
		if err != nil {
			return "", err
		}
		userInGuild := false
		for _, ug := range userGuilds {
			if ug.ID == guildID {
				userInGuild = true
				break
			}
		}
		if !userInGuild {
			logger.Debug(logPrefix+": user is not a member of guild", zap.String("guildID", guildID))
			return "", errIncorrectToken
		}

		// is the bot in the guild?
		botInGuild, err := guilds.Service.IsBotInGuild(guildID)
		if err != nil {
			return "", err
		}
		if !botInGuild {
			logger.Debug(logPrefix+": bot is not in guild", zap.String("guildID", guildID))
			return "", errIncorrectToken
		}
		return guildID, nil
	}

	handleIntentToken := func(c echo.Context, next echo.HandlerFunc, token string) error {
		req := c.Request()
		method := groprometheus.AuthMethodIntentToken
		if !intentTokenAllowedRoutes[req.Method+" "+req.URL.Path] {
			groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultRouteForbidden)
			return echo.NewHTTPError(403, "Token not permitted for this endpoint.")
		}
		if auth.IntentTokensDisabled() {
			groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultDisabled)
			return errInvalidToken
		}
		// Same guard as the JWT branch: without OAuth setup there is no Discord session service to check guilds with.
		if auth.DefaultJWTIssuer == nil {
			groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultUnavailable)
			return echo.NewHTTPError(401, "Bearer authentication is not available.")
		}
		// The lookup runs inside the limiter keyed by client IP (no identifier is set yet), so invalid tokens are
		// rate limited too. Accepted requests then also count against the per-user key shared with JWT requests.
		return rateLimitMiddlewareWithMetrics(method)(func(c echo.Context) error {
			ctx := c.Request().Context()
			it, err := intentTokenRepo.FindByTokenHash(ctx, auth.HashIntentToken(token))
			if err != nil {
				logger.Error("intent token lookup failed", zap.Error(err))
				groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultError)
				return echo.NewHTTPError(500, "Cannot verify token.")
			}
			if it == nil {
				groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultInvalid)
				return errInvalidToken
			}
			if !time.Now().UTC().Before(it.ExpiresAt) {
				groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultExpired)
				return errInvalidToken
			}
			discordUserID := it.DiscordUserID
			// session_id is nil only for a pre-migration token whose user had no session (see migration 000015). It then
			// gets 0 and fails the guild check on a cache miss, as it already did without a session.
			var sessionID uint
			if it.SessionID != nil {
				sessionID = *it.SessionID
			}
			c.Set(CtxKeyIdentifier, discordUserID)

			return rateLimitMiddlewareWithMetrics(method)(func(c echo.Context) error {
				guildID, err := verifyBearerGuild(c, discordUserID, sessionID, "intent token auth")
				if err != nil {
					groprometheus.IncrementAPIAuth(method, guildCheckResult(err))
					return err
				}
				groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultOK)
				return next(&AuthContext{
					Context:       c,
					UserID:        discordUserID,
					GuildID:       guildID,
					IsIntentToken: true,
				})
			})(c)
		})(c)
	}

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if _, ok := skipAuthForPathsMap[c.Request().URL.Path]; ok {
				return next(c)
			}
			if strings.HasPrefix(c.Request().URL.Path, "/auth/") && !authPathsRequiringAuth[c.Request().URL.Path] {
				return next(c)
			}
			if grobotVersion == config.GrobotVersionLocal && strings.HasPrefix(c.Request().URL.Path, "/.test/issue-jwt") {
				return next(c)
			}
			authHeader := c.Request().Header.Get("Authorization")
			headerType, headerValue, err := getHeaderTypeAndValue(authHeader)
			if err != nil {
				result := groprometheus.AuthResultInvalid
				if authHeader == "" {
					result = groprometheus.AuthResultMissing
				}
				groprometheus.IncrementAPIAuth(groprometheus.AuthMethodUnknown, result)
				return echo.NewHTTPError(401, err.Error())
			}
			switch headerType {
			case HeaderTypeBasic:
				// basic
				method := groprometheus.AuthMethodBasic
				decodedAuthHeader, err := base64.StdEncoding.DecodeString(headerValue)
				if err != nil {
					logger.Warn("basic auth: invalid base64 in Authorization header", zap.Error(err))
					groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultInvalid)
					return echo.NewHTTPError(401, "Malformed authentication.")
				}
				splitTokens := strings.Split(string(decodedAuthHeader), ":")
				if len(splitTokens) != 2 {
					groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultInvalid)
					return echo.NewHTTPError(401, "Malformed authentication.")
				}
				clientID := splitTokens[0]
				clientSecret := splitTokens[1]
				c.Set(CtxKeyIdentifier, clientID)

				return rateLimitMiddlewareWithMetrics(method)(func(c echo.Context) error {
					apiClient, err := apiKeyRepo.GetApiClient(&models.ApiClient{
						ClientID: clientID,
					})
					if err != nil {
						groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultError)
						return err
					}
					if apiClient == nil {
						logger.Debug("Cannot find API client in DB.", zap.String(CtxKeyIdentifier, clientID))
						groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultInvalid)
						return errIncorrectToken
					}
					if err := bcrypt.CompareHashAndPassword([]byte(apiClient.ClientSecret), []byte(clientSecret)); err != nil {
						if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
							c.Logger().Error(err)
							groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultError)
							return err
						}
						groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultInvalid)
						return errIncorrectToken
					}

					guildID := auth.GetGuildIDFromScope(apiClient.Scope)
					groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultOK)
					return next(&AuthContext{
						Context: c,
						GuildID: guildID,
					})
				})(c)
			case HeaderTypeBearer:
				if strings.HasPrefix(headerValue, auth.IntentTokenPrefix) {
					return handleIntentToken(c, next, headerValue)
				}
				method := groprometheus.AuthMethodJWT
				ctx := c.Request().Context()
				if auth.DefaultJWTIssuer == nil {
					groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultUnavailable)
					return echo.NewHTTPError(401, "Bearer authentication is not available.")
				}
				userInfo, err := auth.DefaultJWTIssuer.Verify(ctx, headerValue)
				if err != nil {
					result := groprometheus.AuthResultInvalid
					if errors.Is(err, jwt.ErrTokenExpired) {
						result = groprometheus.AuthResultExpired
					}
					groprometheus.IncrementAPIAuth(method, result)
					return errInvalidToken
				}
				logger.Debug("got discord user id", zap.String("DiscordUserID", userInfo.DiscordUserID))
				discordUserID := userInfo.DiscordUserID
				sessionID := userInfo.SessionID
				c.Set(CtxKeyIdentifier, discordUserID)

				return rateLimitMiddlewareWithMetrics(method)(func(c echo.Context) error {
					path := c.Request().URL.Path
					if _, ok := bearerPathSkipGuildIDCheckMap[path]; ok {
						groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultOK)
						return next(&AuthContext{
							Context:   c,
							UserID:    discordUserID,
							GuildID:   "",
							SessionID: sessionID,
						})
					}
					guildID, err := verifyBearerGuild(c, discordUserID, sessionID, "bearer auth")
					if err != nil {
						groprometheus.IncrementAPIAuth(method, guildCheckResult(err))
						return err
					}

					groprometheus.IncrementAPIAuth(method, groprometheus.AuthResultOK)
					return next(&AuthContext{
						Context:   c,
						UserID:    discordUserID,
						GuildID:   guildID,
						SessionID: sessionID,
					})
				})(c)
			default:
				groprometheus.IncrementAPIAuth(groprometheus.AuthMethodUnknown, groprometheus.AuthResultInvalid)
				return echo.NewHTTPError(401, "Unsupported authentication type.")
			}
		}
	}
}

// guildCheckResult maps a verifyBearerGuild error to a grocer_bot_api_auth_total result label.
func guildCheckResult(err error) string {
	if errors.Is(err, errIncorrectToken) {
		return groprometheus.AuthResultGuildDenied
	}
	if errors.Is(err, guilds.ErrBotGuildsNotReady) {
		return groprometheus.AuthResultBotNotReady
	}
	var httpErr *echo.HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.Code {
		case http.StatusBadRequest:
			return groprometheus.AuthResultGuildMissing
		case http.StatusUnauthorized:
			// guilds.Service.GetUserGuilds: Discord rejected the user's stored session.
			return groprometheus.AuthResultDiscordSessionInvalid
		case http.StatusTooManyRequests:
			return groprometheus.AuthResultDiscordRateLimited
		}
	}
	return groprometheus.AuthResultError
}
