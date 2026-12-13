package groprometheus

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	grodb "github.com/verzac/grocer-discord-bot/db"
	"github.com/verzac/grocer-discord-bot/models"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestCollectNonExpiredIntentTokens(t *testing.T) {
	changelog, err := filepath.Abs(filepath.Join("..", "..", "db", "changelog"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GROCER_BOT_DB_SOURCE_CHANGELOG", "file://"+changelog)
	g, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := grodb.Migrate(g, zap.NewNop(), "local"); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	tokens := []models.IntentToken{
		{DiscordUserID: "u1", TokenHash: "h1", ExpiresAt: now.Add(time.Hour)},
		{DiscordUserID: "u2", TokenHash: "h2", ExpiresAt: now.Add(24 * time.Hour)},
		{DiscordUserID: "u3", TokenHash: "h3", ExpiresAt: now.Add(-time.Second)},
	}
	if err := g.Create(&tokens).Error; err != nil {
		t.Fatal(err)
	}

	metricsCache.Delete("non_expired_intent_tokens")
	t.Cleanup(func() { metricsCache.Delete("non_expired_intent_tokens") })

	c := NewOnDemandCollector(g, zap.NewNop())
	ch := make(chan prometheus.Metric, 1)
	c.collectNonExpiredIntentTokens(ch)
	close(ch)

	m, ok := <-ch
	if !ok {
		t.Fatal("no metric collected")
	}
	var out dto.Metric
	if err := m.Write(&out); err != nil {
		t.Fatal(err)
	}
	if got := out.GetGauge().GetValue(); got != 2 {
		t.Fatalf("grocer_bot_intent_tokens_non_expired = %v, want 2", got)
	}
}
