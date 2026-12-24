package groprometheus

import (
	"sync/atomic"

	"github.com/labstack/echo-contrib/echoprometheus"
	"github.com/labstack/echo/v4"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

var (
	// Custom registry
	registry = prometheus.NewRegistry()
	hasInit  = atomic.Bool{}

	// Database connection for on-demand metrics
	db *gorm.DB

	// Simple metric to count Discord servers
	discordServersGauge = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "grocer_bot_discord_servers",
			Help: "Number of Discord servers the bot is in",
		},
	)

	// Counter to track bot command invocations
	commandInvocationCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "grocer_bot_command_invocations_total",
			Help: "Total number of bot command invocations",
		},
		[]string{"command_name"},
	)

	// Counter to track API authentication outcomes by credential type
	apiAuthCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "grocer_bot_api_auth_total",
			Help: "Total number of API authentication attempts by credential type and outcome",
		},
		[]string{"method", "result"},
	)
)

// Values for the "method" label of grocer_bot_api_auth_total.
const (
	AuthMethodIntentToken = "intent_token"
	AuthMethodJWT         = "jwt"
	AuthMethodBasic       = "basic"
	AuthMethodUnknown     = "unknown"
)

// Values for the "result" label of grocer_bot_api_auth_total.
const (
	AuthResultOK             = "ok"
	AuthResultMissing        = "missing"
	AuthResultInvalid        = "invalid"
	AuthResultExpired        = "expired"
	AuthResultRouteForbidden = "route_forbidden"
	AuthResultDisabled       = "disabled"
	AuthResultUnavailable    = "unavailable"
	AuthResultGuildMissing   = "guild_missing"
	AuthResultGuildDenied    = "guild_denied"
	// AuthResultBotNotReady means Discord has not sent the bot's server list yet, so the guild check could not run.
	AuthResultBotNotReady = "bot_not_ready"
	// AuthResultDiscordSessionInvalid means the API credential was valid but Discord rejected the user's stored
	// session during the guild check.
	AuthResultDiscordSessionInvalid = "discord_session_invalid"
	AuthResultDiscordRateLimited    = "discord_rate_limited"
	AuthResultRateLimited           = "rate_limited"
	AuthResultError                 = "error"
)

// SetDB sets the database connection for on-demand metrics
func SetDB(database *gorm.DB) {
	db = database
}

// Registry is the single Prometheus registry for GroBot (custom metrics and Echo HTTP metrics).
func Registry() *prometheus.Registry {
	return registry
}

// PrometheusHandler returns the Prometheus metrics endpoint
func PrometheusHandler() echo.HandlerFunc {
	return echoprometheus.NewHandlerWithConfig(echoprometheus.HandlerConfig{
		Gatherer: registry,
	})
}

// UpdateDiscordServers updates the Discord servers count
func UpdateDiscordServers(count int) {
	discordServersGauge.Set(float64(count))
}

// DiscordServersGauge exposes the Discord servers gauge. It exists for tests; set it with UpdateDiscordServers.
func DiscordServersGauge() prometheus.Gauge {
	return discordServersGauge
}

// IncrementCommandInvocation increments the counter for a specific command
func IncrementCommandInvocation(commandName string) {
	commandInvocationCounter.WithLabelValues(commandName).Inc()
}

// IncrementAPIAuth increments the API authentication counter for a credential type and outcome
func IncrementAPIAuth(method, result string) {
	apiAuthCounter.WithLabelValues(method, result).Inc()
}

// APIAuthCounter exposes the API authentication counter. It exists for tests; record values with IncrementAPIAuth.
func APIAuthCounter() *prometheus.CounterVec {
	return apiAuthCounter
}

// InitMetrics initializes and registers all metrics
func InitMetrics(logger *zap.Logger) {
	logger = logger.Named("prometheus")
	if hasInit.Load() {
		return
	}
	hasInit.Store(true)

	// Register the metrics with our custom registry
	registry.MustRegister(discordServersGauge)
	registry.MustRegister(commandInvocationCounter)
	registry.MustRegister(apiAuthCounter)

	// Register the on-demand collector if we have a database connection
	if db != nil {
		registry.MustRegister(NewOnDemandCollector(db, logger))
	} else {
		logger.Warn("No database connection found for on-demand metrics")
	}
}
