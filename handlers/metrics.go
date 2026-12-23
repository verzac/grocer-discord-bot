package handlers

import (
	"github.com/verzac/grocer-discord-bot/monitoring/groprometheus"
	"github.com/verzac/grocer-discord-bot/services/guilds"
)

func UpdateServerCountMetric() int {
	serverCount := guilds.Service.BotGuildCount()
	groprometheus.UpdateDiscordServers(serverCount)
	return serverCount
}
