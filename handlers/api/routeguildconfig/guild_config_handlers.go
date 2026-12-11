package routeguildconfig

import (
	"encoding/json"

	"github.com/labstack/echo/v4"
	"github.com/verzac/grocer-discord-bot/dto"
	apimw "github.com/verzac/grocer-discord-bot/handlers/api/middleware"
	"github.com/verzac/grocer-discord-bot/models"
	"github.com/verzac/grocer-discord-bot/repositories"
	"github.com/verzac/grocer-discord-bot/services/guilds"
	"go.uber.org/zap"
)

// Register mounts GET and PATCH /guild-config. The guild comes from AuthContext (X-Guild-ID for Bearer, the API
// client's scope for Basic). PATCH requires Bearer auth and the Administrator permission in the guild.
func Register(e *echo.Echo, logger *zap.Logger, guildConfigRepo repositories.GuildConfigRepository) {
	logger = logger.Named("guildconfig")

	e.GET("/guild-config", func(c echo.Context) error {
		authContext := c.(*apimw.AuthContext)
		config, err := getOrDefault(guildConfigRepo, authContext.GuildID)
		if err != nil {
			return err
		}
		canEdit, err := canEdit(c, authContext)
		if err != nil {
			return err
		}
		return c.JSON(200, toResponse(config, canEdit))
	})

	e.PATCH("/guild-config", func(c echo.Context) error {
		authContext := c.(*apimw.AuthContext)
		if authContext.UserID == "" {
			return echo.NewHTTPError(403, "Changing the server configuration requires a user login.")
		}
		allowed, err := canEdit(c, authContext)
		if err != nil {
			return err
		}
		if !allowed {
			return echo.NewHTTPError(403, "Administrator permission required.")
		}

		req := dto.GuildConfigPatchRequest{}
		decoder := json.NewDecoder(c.Request().Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			return echo.NewHTTPError(400, "Invalid request body.")
		}
		if req.AppIntentsEnabled == nil {
			return echo.NewHTTPError(400, "app_intents_enabled is required.")
		}

		config, err := getOrDefault(guildConfigRepo, authContext.GuildID)
		if err != nil {
			return err
		}
		config.EnableAppIntents = *req.AppIntentsEnabled
		if err := guildConfigRepo.Put(config); err != nil {
			return err
		}
		logger.Info("Guild config updated.",
			zap.String("guildID", authContext.GuildID),
			zap.String("userID", authContext.UserID),
			zap.Bool("appIntentsEnabled", config.EnableAppIntents),
		)
		return c.JSON(200, toResponse(config, true))
	})
}

func getOrDefault(repo repositories.GuildConfigRepository, guildID string) (*models.GuildConfig, error) {
	config, err := repo.Get(guildID)
	if err != nil {
		return nil, err
	}
	if config == nil {
		config = &models.GuildConfig{GuildID: guildID}
	}
	return config, nil
}

// canEdit reports whether the caller is an Administrator of the request's guild. Basic (API client) auth never can.
// The guild list is the same cached Discord response the auth middleware used to check membership.
func canEdit(c echo.Context, authContext *apimw.AuthContext) (bool, error) {
	if authContext.UserID == "" {
		return false, nil
	}
	userGuilds, err := guilds.Service.GetUserGuilds(c.Request().Context(), authContext.UserID)
	if err != nil {
		return false, err
	}
	for _, g := range userGuilds {
		if g.ID == authContext.GuildID {
			return guilds.IsAdmin(g), nil
		}
	}
	return false, nil
}

func toResponse(config *models.GuildConfig, canEdit bool) dto.GuildConfigResponse {
	return dto.GuildConfigResponse{
		AppIntentsEnabled: config.EnableAppIntents,
		UseEphemeral:      config.UseEphemeral,
		UseGrobulkReplace: !config.UseGrobulkAppend,
		CanEdit:           canEdit,
	}
}
