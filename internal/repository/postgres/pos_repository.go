package postgres

import (
	"context"
	"errors"
	"time"

	domainPOS "chawy-erp-api/internal/domain/pos"
	"chawy-erp-api/pkg/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PosRepository stores the booth config and bills.
type PosRepository struct {
	db *gorm.DB
}

// NewPosRepository builds the repository.
func NewPosRepository(db *gorm.DB) domainPOS.Repository {
	return &PosRepository{db: db}
}

func (r *PosRepository) getDB(ctx context.Context) *gorm.DB {
	return database.GetDBFromContext(ctx, r.db)
}

// GetConfig returns nil, nil before the first save.
func (r *PosRepository) GetConfig(ctx context.Context) (*domainPOS.ConfigRecord, error) {
	var rec domainPOS.ConfigRecord
	err := r.getDB(ctx).Where("id = ?", domainPOS.ConfigRowID).First(&rec).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &rec, nil
}

// SaveConfig upserts the single config row.
func (r *PosRepository) SaveConfig(ctx context.Context, rec *domainPOS.ConfigRecord) error {
	return r.getDB(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"data", "updated_by", "updated_at"}),
	}).Create(rec).Error
}

func (r *PosRepository) FindByClientRef(ctx context.Context, ref string) (*domainPOS.Sale, error) {
	var s domainPOS.Sale
	err := r.getDB(ctx).Where("client_ref = ?", ref).First(&s).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

func (r *PosRepository) FindByIDForUpdate(ctx context.Context, id uint) (*domainPOS.Sale, error) {
	var s domainPOS.Sale
	err := r.getDB(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&s).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

func (r *PosRepository) Create(ctx context.Context, s *domainPOS.Sale) error {
	return r.getDB(ctx).Create(s).Error
}

func (r *PosRepository) SetSaleNo(ctx context.Context, id uint, no string) error {
	return r.getDB(ctx).Model(&domainPOS.Sale{}).Where("id = ?", id).Update("sale_no", no).Error
}

func (r *PosRepository) MarkVoided(ctx context.Context, id uint, by, reason string, at time.Time) error {
	return r.getDB(ctx).Model(&domainPOS.Sale{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status": domainPOS.StatusVoided, "voided_at": at, "voided_by": by, "void_reason": reason,
	}).Error
}

func (r *PosRepository) List(ctx context.Context, f domainPOS.SaleFilter) ([]domainPOS.Sale, error) {
	var out []domainPOS.Sale
	q := r.getDB(ctx).Where("created_at >= ? AND created_at < ?", f.From, f.To).Order("created_at ASC, id ASC")
	if f.Limit > 0 {
		q = q.Limit(f.Limit)
	}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}
