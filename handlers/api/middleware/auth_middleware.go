package middleware

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/verzac/grocer-discord-bot/auth"
	"github.com/verzac/grocer-discord-bot/config"
	"github.com/verzac/grocer-discord-bot/models"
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
	// IsIntentToken is true when the request authenticated with a "gbi_" intent token.
	IsIntentToken bool
}

const (
	CtxKeyIdentifier = "sub"
	// ErrMsgAppIntentsDisabled is returned to intent token requests for guilds that have not enabled app intents.
	ErrMsgAppIntentsDisabled = "App intents are disabled for this server."
)

var (
	errIncorrectToken             = echo.NewHTTPError(403, "Forbidden.")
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

func AuthMiddleware(apiKeyRepo repositories.ApiClientRepository, intentTokenRepo repositories.IntentTokenRepository, guildConfigRepo repositories.GuildConfigRepository, logger *zap.Logger, grobotVersion string, discordSess *discordgo.Session) echo.MiddlewareFunc {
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

	// verifyBearerGuild resolves X-Guild-ID and checks that both the user and the bot are in that guild.
	// logPrefix identifies the credential type in debug logs.
	verifyBearerGuild := func(c echo.Context, discordUserID string, logPrefix string) (string, error) {
		guildID := strings.TrimSpace(c.Request().Header.Get(HeaderXGuildID))
		if guildID == "" {
			return "", echo.NewHTTPError(400, "X-Guild-ID header is required.")
		}
		if discordSess == nil {
			return "", echo.NewHTTPError(500, "Cannot verify token.")
		}

		// is the user in the guild?
		userGuilds, err := guilds.Service.GetUserGuilds(c.Request().Context(), discordUserID)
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
		botInGuild := false
		for _, g := range discordSess.State.Guilds {
			if g != nil && g.ID == guildID {
				botInGuild = true
				break
			}
		}
		if !botInGuild {
			logger.Debug(logPrefix+": bot is not in guild", zap.String("guildID", guildID))
			return "", errIncorrectToken
		}
		return guildID, nil
	}

	handleIntentToken := func(c echo.Context, next echo.HandlerFunc, token string) error {
		req := c.Request()
		if !intentTokenAllowedRoutes[req.Method+" "+req.URL.Path] {
			return echo.NewHTTPError(403, "Token not permitted for this endpoint.")
		}
		if auth.IntentTokensDisabled() {
			return echo.NewHTTPError(401, "Invalid token.")
		}
		// Same guard as the JWT branch: without OAuth setup there is no Discord session service to check guilds with.
		if auth.DefaultJWTIssuer == nil {
			return echo.NewHTTPError(401, "Bearer authentication is not available.")
		}
		// The lookup runs inside the limiter keyed by client IP (no identifier is set yet), so invalid tokens are
		// rate limited too. Accepted requests then also count against the per-user key shared with JWT requests.
		return rateLimitMiddleware(func(c echo.Context) error {
			ctx := c.Request().Context()
			it, err := intentTokenRepo.FindByTokenHash(ctx, auth.HashIntentToken(token))
			if err != nil {
				logger.Error("intent token lookup failed", zap.Error(err))
				return echo.NewHTTPError(500, "Cannot verify token.")
			}
			if it == nil || !time.Now().UTC().Before(it.ExpiresAt) {
				return echo.NewHTTPError(401, "Invalid token.")
			}
			discordUserID := it.DiscordUserID
			c.Set(CtxKeyIdentifier, discordUserID)

			return rateLimitMiddleware(func(c echo.Context) error {
				guildID, err := verifyBearerGuild(c, discordUserID, "intent token auth")
				if err != nil {
					return err
				}
				// App intents are opt-in per guild; a guild without a config row has not opted in.
				guildConfig, err := guildConfigRepo.Get(guildID)
				if err != nil {
					logger.Error("guild config lookup failed", zap.Error(err))
					return echo.NewHTTPError(500, "Cannot verify token.")
				}
				if guildConfig == nil || !guildConfig.EnableAppIntents {
					return echo.NewHTTPError(403, ErrMsgAppIntentsDisabled)
				}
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
				return echo.NewHTTPError(401, err.Error())
			}
			switch headerType {
			case HeaderTypeBasic:
				// basic
				decodedAuthHeader, err := base64.StdEncoding.DecodeString(headerValue)
				if err != nil {
					logger.Warn("basic auth: invalid base64 in Authorization header", zap.Error(err))
					return echo.NewHTTPError(401, "Malformed authentication.")
				}
				splitTokens := strings.Split(string(decodedAuthHeader), ":")
				if len(splitTokens) != 2 {
					return echo.NewHTTPError(401, "Malformed authentication.")
				}
				clientID := splitTokens[0]
				clientSecret := splitTokens[1]
				c.Set(CtxKeyIdentifier, clientID)

				return rateLimitMiddleware(func(c echo.Context) error {
					apiClient, err := apiKeyRepo.GetApiClient(&models.ApiClient{
						ClientID: clientID,
					})
					if err != nil {
						return err
					}
					if apiClient == nil {
						logger.Debug("Cannot find API client in DB.", zap.String(CtxKeyIdentifier, clientID))
						return errIncorrectToken
					}
					if err := bcrypt.CompareHashAndPassword([]byte(apiClient.ClientSecret), []byte(clientSecret)); err != nil {
						if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
							c.Logger().Error(err)
							return err
						}
						return errIncorrectToken
					}

					guildID := auth.GetGuildIDFromScope(apiClient.Scope)
					return next(&AuthContext{
						Context: c,
						GuildID: guildID,
					})
				})(c)
			case HeaderTypeBearer:
				if strings.HasPrefix(headerValue, auth.IntentTokenPrefix) {
					return handleIntentToken(c, next, headerValue)
				}
				ctx := c.Request().Context()
				if auth.DefaultJWTIssuer == nil {
					return echo.NewHTTPError(401, "Bearer authentication is not available.")
				}
				userInfo, err := auth.DefaultJWTIssuer.Verify(ctx, headerValue)
				if err != nil {
					return echo.NewHTTPError(401, "Invalid token.")
				}
				logger.Debug("got discord user id", zap.String("DiscordUserID", userInfo.DiscordUserID))
				discordUserID := userInfo.DiscordUserID
				c.Set(CtxKeyIdentifier, discordUserID)

				return rateLimitMiddleware(func(c echo.Context) error {
					path := c.Request().URL.Path
					if _, ok := bearerPathSkipGuildIDCheckMap[path]; ok {
						return next(&AuthContext{
							Context: c,
							UserID:  discordUserID,
							GuildID: "",
						})
					}
					guildID, err := verifyBearerGuild(c, discordUserID, "bearer auth")
					if err != nil {
						return err
					}

					return next(&AuthContext{
						Context: c,
						UserID:  discordUserID,
						GuildID: guildID,
					})
				})(c)
			default:
				return echo.NewHTTPError(401, "Unsupported authentication type.")
			}
		}
	}
}
