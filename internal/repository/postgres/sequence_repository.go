package postgres

import (
	"context"
	"strings"
	"time"

	domainSeq "chawy-erp-api/internal/domain/sequence"
	"chawy-erp-api/pkg/database"

	"gorm.io/gorm"
)

type SequenceRepository struct {
	db *gorm.DB
}

func NewSequenceRepository(db *gorm.DB) domainSeq.Repository {
	return &SequenceRepository{db: db}
}

func (r *SequenceRepository) getDB(ctx context.Context) *gorm.DB {
	return database.GetDBFromContext(ctx, r.db)
}

func (r *SequenceRepository) NextNumber(ctx context.Context, docType string, dateStr string) (int, error) {
	db := r.getDB(ctx)
	docType = strings.ToUpper(strings.TrimSpace(docType))
	dateStr = strings.TrimSpace(dateStr)
	now := time.Now()

	// Single atomic upsert works on both PostgreSQL and SQLite 3.35+ without
	// causing SQLSTATE 25P02 aborted transactions on concurrent first inserts.
	var nextNum int
	err := db.Raw(`
		INSERT INTO document_sequences (document_type, business_date, last_number, created_at, updated_at)
		VALUES (?, ?, 1, ?, ?)
		ON CONFLICT (document_type, business_date)
		DO UPDATE SET last_number = document_sequences.last_number + 1, updated_at = ?
		RETURNING last_number
	`, docType, dateStr, now, now, now).Scan(&nextNum).Error
	if err != nil {
		return 0, err
	}
	return nextNum, nil
}
