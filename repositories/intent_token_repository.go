package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/verzac/grocer-discord-bot/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var _ IntentTokenRepository = &IntentTokenRepositoryImpl{}

type IntentTokenRepository interface {
	// Upsert stores token as its session's only intent token, replacing any existing one in a single statement.
	// token.SessionID is required.
	Upsert(ctx context.Context, token *models.IntentToken) error
	FindByTokenHash(ctx context.Context, hash string) (*models.IntentToken, error)
	DeleteByDiscordUserID(ctx context.Context, discordUserID string) error
	DeleteBySessionID(ctx context.Context, sessionID uint, discordUserID string) error
	DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error
}

// ErrIntentTokenSessionRequired is returned by Upsert when the token has no SessionID.
var ErrIntentTokenSessionRequired = errors.New("intent token requires a session id")

type IntentTokenRepositoryImpl struct {
	DB *gorm.DB
}

func (r *IntentTokenRepositoryImpl) Upsert(ctx context.Context, token *models.IntentToken) error {
	// Relies on the unique index on session_id. SQLite treats NULLs in a unique index as distinct, so a
	// token without a session would never conflict and would add a row instead of replacing one.
	if token.SessionID == nil {
		return ErrIntentTokenSessionRequired
	}
	// On the update path SQLite does not refresh last_insert_rowid, so token.ID may not reflect the stored row.
	return r.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "session_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"token_hash", "expires_at", "created_at"}),
	}).Create(token).Error
}

func (r *IntentTokenRepositoryImpl) FindByTokenHash(ctx context.Context, hash string) (*models.IntentToken, error) {
	var t models.IntentToken
	if err := r.DB.WithContext(ctx).Where("token_hash = ?", hash).First(&t).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &t, nil
}

func (r *IntentTokenRepositoryImpl) DeleteByDiscordUserID(ctx context.Context, discordUserID string) error {
	return r.DB.WithContext(ctx).Where("discord_user_id = ?", discordUserID).Delete(&models.IntentToken{}).Error
}

func (r *IntentTokenRepositoryImpl) DeleteBySessionID(ctx context.Context, sessionID uint, discordUserID string) error {
	return r.DB.WithContext(ctx).Where("session_id = ? AND discord_user_id = ?", sessionID, discordUserID).Delete(&models.IntentToken{}).Error
}

func (r *IntentTokenRepositoryImpl) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	return r.DB.WithContext(ctx).Where("discord_user_id = ? AND expires_at < ?", discordUserID, now).Delete(&models.IntentToken{}).Error
}
