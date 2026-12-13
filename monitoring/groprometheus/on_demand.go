package groprometheus

import (
	"time"

	"github.com/patrickmn/go-cache"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/verzac/grocer-discord-bot/models"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

var metricsCache = cache.New(5*time.Minute, 10*time.Minute)

// OnDemandCollector implements prometheus.Collector for metrics that need database queries
type OnDemandCollector struct {
	db     *gorm.DB
	logger *zap.Logger

	// Metrics
	monthlyActiveUsersGauge     *prometheus.Desc
	weeklyActiveUsersGauge      *prometheus.Desc
	dailyActiveUsersGauge       *prometheus.Desc
	totalGroceryEntriesGauge    *prometheus.Desc
	activeGuildsGauge           *prometheus.Desc
	totalGroceryListsGauge      *prometheus.Desc
	nonExpiredUserSessionsGauge *prometheus.Desc
	nonExpiredIntentTokensGauge *prometheus.Desc
}

// NewOnDemandCollector creates a new collector for on-demand metrics
func NewOnDemandCollector(database *gorm.DB, logger *zap.Logger) *OnDemandCollector {
	return &OnDemandCollector{
		db:     database,
		logger: logger,
		monthlyActiveUsersGauge: prometheus.NewDesc(
			"grocer_bot_monthly_active_users",
			"Number of unique users who have interacted with the bot in the last 30 days",
			nil, nil,
		),
		weeklyActiveUsersGauge: prometheus.NewDesc(
			"grocer_bot_weekly_active_users",
			"Number of unique users who have interacted with the bot in the last 7 days",
			nil, nil,
		),
		dailyActiveUsersGauge: prometheus.NewDesc(
			"grocer_bot_daily_active_users",
			"Number of unique users who have interacted with the bot in the last 24 hours",
			nil, nil,
		),
		totalGroceryEntriesGauge: prometheus.NewDesc(
			"grocer_bot_total_grocery_entries",
			"Total number of grocery entries in the database",
			nil, nil,
		),
		activeGuildsGauge: prometheus.NewDesc(
			"grocer_bot_active_guilds",
			"Number of guilds with grocery entries in the last 30 days",
			nil, nil,
		),
		totalGroceryListsGauge: prometheus.NewDesc(
			"grocer_bot_total_grocery_lists",
			"Total number of grocery lists in the database",
			nil, nil,
		),
		nonExpiredUserSessionsGauge: prometheus.NewDesc(
			"grocer_bot_user_sessions_non_expired",
			"Number of stored OAuth user sessions whose refresh token is not yet expired (refresh_token_expiry > now UTC)",
			nil, nil,
		),
		nonExpiredIntentTokensGauge: prometheus.NewDesc(
			"grocer_bot_intent_tokens_non_expired",
			"Number of stored intent tokens that are not yet expired (expires_at > now UTC), regardless of DISABLE_INTENT_TOKENS",
			nil, nil,
		),
	}
}

// Describe implements prometheus.Collector
func (c *OnDemandCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.monthlyActiveUsersGauge
	ch <- c.weeklyActiveUsersGauge
	ch <- c.dailyActiveUsersGauge
	ch <- c.totalGroceryEntriesGauge
	ch <- c.activeGuildsGauge
	ch <- c.totalGroceryListsGauge
	ch <- c.nonExpiredUserSessionsGauge
	ch <- c.nonExpiredIntentTokensGauge
}

// Collect implements prometheus.Collector
func (c *OnDemandCollector) Collect(ch chan<- prometheus.Metric) {
	if c.db == nil {
		c.logger.Warn("No database connection found for on-demand metrics")
		return
	}

	// Collect all on-demand metrics
	c.collectActiveUsers(ch)
	c.collectTotalGroceryEntries(ch)
	c.collectActiveGuilds(ch)
	c.collectGroceryListStats(ch)
	c.collectNonExpiredUserSessions(ch)
	c.collectNonExpiredIntentTokens(ch)
}

// collectActiveUsers collects daily, weekly, and monthly active user counts
func (c *OnDemandCollector) collectActiveUsers(ch chan<- prometheus.Metric) {
	now := time.Now()

	// Daily active users (last 24 hours)
	dailyKey := "daily_active_users"
	if cached, found := metricsCache.Get(dailyKey); found {
		ch <- prometheus.MustNewConstMetric(c.dailyActiveUsersGauge, prometheus.GaugeValue, cached.(float64))
	} else {
		dailyCount := c.getActiveUserCount(now.AddDate(0, 0, -1))
		metricsCache.Set(dailyKey, float64(dailyCount), cache.DefaultExpiration)
		ch <- prometheus.MustNewConstMetric(c.dailyActiveUsersGauge, prometheus.GaugeValue, float64(dailyCount))
	}

	// Weekly active users (last 7 days)
	weeklyKey := "weekly_active_users"
	if cached, found := metricsCache.Get(weeklyKey); found {
		ch <- prometheus.MustNewConstMetric(c.weeklyActiveUsersGauge, prometheus.GaugeValue, cached.(float64))
	} else {
		weeklyCount := c.getActiveUserCount(now.AddDate(0, 0, -7))
		metricsCache.Set(weeklyKey, float64(weeklyCount), cache.DefaultExpiration)
		ch <- prometheus.MustNewConstMetric(c.weeklyActiveUsersGauge, prometheus.GaugeValue, float64(weeklyCount))
	}

	// Monthly active users (last 30 days)
	monthlyKey := "monthly_active_users"
	if cached, found := metricsCache.Get(monthlyKey); found {
		ch <- prometheus.MustNewConstMetric(c.monthlyActiveUsersGauge, prometheus.GaugeValue, cached.(float64))
	} else {
		monthlyCount := c.getActiveUserCount(now.AddDate(0, 0, -30))
		metricsCache.Set(monthlyKey, float64(monthlyCount), cache.DefaultExpiration)
		ch <- prometheus.MustNewConstMetric(c.monthlyActiveUsersGauge, prometheus.GaugeValue, float64(monthlyCount))
	}
}

// getActiveUserCount counts unique users who have interacted since the given time
func (c *OnDemandCollector) getActiveUserCount(since time.Time) int64 {
	var count int64

	// Count unique users who have created or updated grocery entries since the given time
	err := c.db.Model(&models.GroceryEntry{}).
		Select("COUNT(DISTINCT updated_by_id)").
		Where("grocery_entries.updated_at >= ? AND grocery_entries.updated_by_id IS NOT NULL", since).
		Count(&count).Error

	if err != nil {
		c.logger.Error("Failed to get active user count",
			zap.Time("since", since),
			zap.Error(err))
		// Return 0 on error, but in production you might want to log this
		return 0
	}

	return count
}

// collectTotalGroceryEntries collects the total number of grocery entries
func (c *OnDemandCollector) collectTotalGroceryEntries(ch chan<- prometheus.Metric) {
	key := "total_grocery_entries"
	if cached, found := metricsCache.Get(key); found {
		ch <- prometheus.MustNewConstMetric(c.totalGroceryEntriesGauge, prometheus.GaugeValue, cached.(float64))
		return
	}

	var count int64
	err := c.db.Model(&models.GroceryEntry{}).
		Select("COUNT(*)").
		Count(&count).Error

	if err != nil {
		c.logger.Error("Failed to get total grocery entries count", zap.Error(err))
		return
	}

	metricsCache.Set(key, float64(count), cache.DefaultExpiration)
	ch <- prometheus.MustNewConstMetric(c.totalGroceryEntriesGauge, prometheus.GaugeValue, float64(count))
}

// collectActiveGuilds collects the number of guilds with recent activity
func (c *OnDemandCollector) collectActiveGuilds(ch chan<- prometheus.Metric) {
	key := "active_guilds"
	if cached, found := metricsCache.Get(key); found {
		ch <- prometheus.MustNewConstMetric(c.activeGuildsGauge, prometheus.GaugeValue, cached.(float64))
		return
	}

	var count int64
	thirtyDaysAgo := time.Now().AddDate(0, 0, -30)

	err := c.db.Model(&models.GroceryEntry{}).
		Select("COUNT(DISTINCT guild_id)").
		Where("grocery_entries.updated_at >= ?", thirtyDaysAgo).
		Count(&count).Error

	if err != nil {
		c.logger.Error("Failed to get active guilds count",
			zap.Time("since", thirtyDaysAgo),
			zap.Error(err))
		return
	}

	metricsCache.Set(key, float64(count), cache.DefaultExpiration)
	ch <- prometheus.MustNewConstMetric(c.activeGuildsGauge, prometheus.GaugeValue, float64(count))
}

// collectGroceryListStats collects grocery list statistics
func (c *OnDemandCollector) collectGroceryListStats(ch chan<- prometheus.Metric) {
	// Count total grocery lists
	listCountKey := "total_grocery_lists"
	var listCount int64
	if cached, found := metricsCache.Get(listCountKey); found {
		ch <- prometheus.MustNewConstMetric(c.totalGroceryListsGauge, prometheus.GaugeValue, cached.(float64))
	} else {
		err := c.db.Model(&models.GroceryList{}).
			Select("COUNT(*)").
			Count(&listCount).Error

		if err != nil {
			c.logger.Error("Failed to get total grocery lists count", zap.Error(err))
			return
		}

		metricsCache.Set(listCountKey, float64(listCount), cache.DefaultExpiration)
		ch <- prometheus.MustNewConstMetric(c.totalGroceryListsGauge, prometheus.GaugeValue, float64(listCount))
	}
}

func (c *OnDemandCollector) collectNonExpiredUserSessions(ch chan<- prometheus.Metric) {
	key := "non_expired_user_sessions"
	if cached, found := metricsCache.Get(key); found {
		ch <- prometheus.MustNewConstMetric(c.nonExpiredUserSessionsGauge, prometheus.GaugeValue, cached.(float64))
		return
	}

	var count int64
	now := time.Now().UTC()
	err := c.db.Model(&models.UserSession{}).
		Where("refresh_token_expiry > ?", now).
		Count(&count).Error

	if err != nil {
		c.logger.Error("Failed to count non-expired user sessions", zap.Error(err))
		return
	}

	metricsCache.Set(key, float64(count), cache.DefaultExpiration)
	ch <- prometheus.MustNewConstMetric(c.nonExpiredUserSessionsGauge, prometheus.GaugeValue, float64(count))
}

func (c *OnDemandCollector) collectNonExpiredIntentTokens(ch chan<- prometheus.Metric) {
	key := "non_expired_intent_tokens"
	if cached, found := metricsCache.Get(key); found {
		ch <- prometheus.MustNewConstMetric(c.nonExpiredIntentTokensGauge, prometheus.GaugeValue, cached.(float64))
		return
	}

	var count int64
	now := time.Now().UTC()
	err := c.db.Model(&models.IntentToken{}).
		Where("expires_at > ?", now).
		Count(&count).Error

	if err != nil {
		c.logger.Error("Failed to count non-expired intent tokens", zap.Error(err))
		return
	}

	metricsCache.Set(key, float64(count), cache.DefaultExpiration)
	ch <- prometheus.MustNewConstMetric(c.nonExpiredIntentTokensGauge, prometheus.GaugeValue, float64(count))
}
