package db

import (
	"time"

	"gorm.io/gorm"
)

type OutboxRepository struct {
	db *gorm.DB
}

func NewOutboxRepository(db *gorm.DB) *OutboxRepository {
	return &OutboxRepository{db: db}
}

func (r *OutboxRepository) FetchUnpublished(limit int) ([]OutboxEvent, error) {
	var events []OutboxEvent
	if limit <= 0 {
		return events, nil
	}
	err := r.db.
		Where("published_at IS NULL").
		Order("created_at").
		Limit(limit).
		Find(&events).Error
	return events, err
}

func (r *OutboxRepository) MarkPublished(id string) error {
	return r.db.
		Model(&OutboxEvent{}).
		Where("id = ? AND published_at IS NULL", id).
		Update("published_at", time.Now()).Error
}
