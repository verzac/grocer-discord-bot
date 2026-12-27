package repositories

import (
	"context"
	"time"

	"github.com/verzac/grocer-discord-bot/models"
	"gorm.io/gorm"
)

var _ UserSessionRepository = &UserSessionRepositoryImpl{}

type UserSessionRepository interface {
	WithContext(ctx context.Context) UserSessionRepository
	CreateSession(ctx context.Context, session *models.UserSession) error
	FindByRefreshTokenHash(ctx context.Context, hash string) (*models.UserSession, error)
	// FindByDiscordUserID returns the user's newest session, or nil when there is none.
	FindByDiscordUserID(ctx context.Context, discordUserID string) (*models.UserSession, error)
	// FindByID returns the session only if it belongs to discordUserID.
	FindByID(ctx context.Context, id uint, discordUserID string) (*models.UserSession, error)
	// ListByDiscordUserID returns the user's sessions, newest first.
	ListByDiscordUserID(ctx context.Context, discordUserID string) ([]models.UserSession, error)
	// UpdateRefreshToken writes only the refresh token columns, so it cannot undo a concurrent Discord token rotation.
	// It reports false when the session no longer exists.
	UpdateRefreshToken(ctx context.Context, id uint, hash string, expiry time.Time) (bool, error)
	// UpdateDiscordTokens writes only the Discord token columns, so it cannot undo a concurrent refresh token rotation.
	UpdateDiscordTokens(ctx context.Context, id uint, encAccess, encRefresh string, expiry time.Time) error
	DeleteByID(ctx context.Context, id uint, discordUserID string) error
	DeleteByDiscordUserID(ctx context.Context, discordUserID string) error
	DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error
}

type UserSessionRepositoryImpl struct {
	DB *gorm.DB
}

func (r *UserSessionRepositoryImpl) WithContext(ctx context.Context) UserSessionRepository {
	return &UserSessionRepositoryImpl{DB: r.DB.WithContext(ctx)}
}

func (r *UserSessionRepositoryImpl) CreateSession(ctx context.Context, session *models.UserSession) error {
	return r.DB.WithContext(ctx).Create(session).Error
}

func (r *UserSessionRepositoryImpl) FindByRefreshTokenHash(ctx context.Context, hash string) (*models.UserSession, error) {
	var s models.UserSession
	if err := r.DB.WithContext(ctx).Where("refresh_token_hash = ?", hash).First(&s).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

func (r *UserSessionRepositoryImpl) FindByDiscordUserID(ctx context.Context, discordUserID string) (*models.UserSession, error) {
	var s models.UserSession
	if err := r.DB.WithContext(ctx).Where("discord_user_id = ?", discordUserID).Order("id DESC").First(&s).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

func (r *UserSessionRepositoryImpl) FindByID(ctx context.Context, id uint, discordUserID string) (*models.UserSession, error) {
	var s models.UserSession
	if err := r.DB.WithContext(ctx).Where("id = ? AND discord_user_id = ?", id, discordUserID).First(&s).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

func (r *UserSessionRepositoryImpl) ListByDiscordUserID(ctx context.Context, discordUserID string) ([]models.UserSession, error) {
	var sessions []models.UserSession
	if err := r.DB.WithContext(ctx).Where("discord_user_id = ?", discordUserID).Order("id DESC").Find(&sessions).Error; err != nil {
		return nil, err
	}
	return sessions, nil
}

func (r *UserSessionRepositoryImpl) UpdateRefreshToken(ctx context.Context, id uint, hash string, expiry time.Time) (bool, error) {
	res := r.DB.WithContext(ctx).Model(&models.UserSession{ID: id}).Updates(map[string]any{
		"refresh_token_hash":   hash,
		"refresh_token_expiry": expiry,
	})
	return res.RowsAffected > 0, res.Error
}

func (r *UserSessionRepositoryImpl) UpdateDiscordTokens(ctx context.Context, id uint, encAccess, encRefresh string, expiry time.Time) error {
	return r.DB.WithContext(ctx).Model(&models.UserSession{ID: id}).Updates(map[string]any{
		"encrypted_discord_access_token":  encAccess,
		"encrypted_discord_refresh_token": encRefresh,
		"discord_token_expiry":            expiry,
	}).Error
}

func (r *UserSessionRepositoryImpl) DeleteByID(ctx context.Context, id uint, discordUserID string) error {
	return r.DB.WithContext(ctx).Where("id = ? AND discord_user_id = ?", id, discordUserID).Delete(&models.UserSession{}).Error
}

func (r *UserSessionRepositoryImpl) DeleteByDiscordUserID(ctx context.Context, discordUserID string) error {
	return r.DB.WithContext(ctx).Where("discord_user_id = ?", discordUserID).Delete(&models.UserSession{}).Error
}

func (r *UserSessionRepositoryImpl) DeleteExpiredByDiscordUserID(ctx context.Context, discordUserID string, now time.Time) error {
	return r.DB.WithContext(ctx).Where("discord_user_id = ? AND refresh_token_expiry < ?", discordUserID, now).Delete(&models.UserSession{}).Error
}
