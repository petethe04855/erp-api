package postgres

import (
	"context"
	"errors"
	"time"

	"chawy-erp-api/internal/domain/invoice"
	"chawy-erp-api/pkg/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type InvoiceRepository struct {
	db *gorm.DB
}

func NewInvoiceRepository(db *gorm.DB) invoice.Repository {
	return &InvoiceRepository{db: db}
}

func (r *InvoiceRepository) getDB(ctx context.Context) *gorm.DB {
	return database.GetDBFromContext(ctx, r.db)
}

func (r *InvoiceRepository) Create(ctx context.Context, inv *invoice.Invoice) error {
	return r.getDB(ctx).Create(inv).Error
}

func (r *InvoiceRepository) FindByID(ctx context.Context, id uint) (*invoice.Invoice, error) {
	var inv invoice.Invoice
	err := r.getDB(ctx).First(&inv, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r.populateCreatorNames(ctx, []*invoice.Invoice{&inv})
	return &inv, nil
}

// FindByIDForUpdate locks the invoice row with SELECT ... FOR UPDATE so
// concurrent payments cannot overwrite each other's PaidAmount (FULL-18).
func (r *InvoiceRepository) FindByIDForUpdate(ctx context.Context, id uint) (*invoice.Invoice, error) {
	var inv invoice.Invoice
	err := r.getDB(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&inv, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &inv, nil
}

func (r *InvoiceRepository) FindByOrderID(ctx context.Context, orderID uint) (*invoice.Invoice, error) {
	var inv invoice.Invoice
	err := r.getDB(ctx).Where("order_id = ?", orderID).First(&inv).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r.populateCreatorNames(ctx, []*invoice.Invoice{&inv})
	return &inv, nil
}

// FindByOrderRef resolves the invoice attached to an order by order id or
// order number, mirroring the workspace invoice lookup.
func (r *InvoiceRepository) FindByOrderRef(ctx context.Context, orderID uint, orderNo string) (*invoice.Invoice, error) {
	var inv invoice.Invoice
	err := r.getDB(ctx).Where("order_id = ? OR order_no = ?", orderID, orderNo).First(&inv).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r.populateCreatorNames(ctx, []*invoice.Invoice{&inv})
	return &inv, nil
}

func (r *InvoiceRepository) FindByInvoiceNo(ctx context.Context, no string) (*invoice.Invoice, error) {
	var inv invoice.Invoice
	err := r.getDB(ctx).Where("invoice_no = ?", no).First(&inv).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r.populateCreatorNames(ctx, []*invoice.Invoice{&inv})
	return &inv, nil
}

func (r *InvoiceRepository) FindAll(ctx context.Context, q invoice.Query) ([]invoice.Invoice, int64, error) {
	var items []invoice.Invoice
	var total int64

	tx := r.getDB(ctx).Model(&invoice.Invoice{})

	if q.Search != "" {
		pat := likePattern(q.Search)
		tx = tx.Where("invoice_no ILIKE ? ESCAPE '\\' OR order_no ILIKE ? ESCAPE '\\' OR customer_name ILIKE ? ESCAPE '\\'", pat, pat, pat)
	}
	if q.OverdueOnly {
		now := time.Now().In(bangkokLocation())
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, bangkokLocation())
		tx = tx.Where("status != 'PAID' AND status != 'CANCELLED' AND due_date IS NOT NULL AND due_date < ? AND (amount - paid_amount) > 0", today)
	}
	if q.Status != "" {
		tx = tx.Where("status = ?", q.Status)
	}

	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := calcOffset(q.Page, q.Limit)

	err := tx.Offset(offset).Limit(q.Limit).Order("id DESC").Find(&items).Error
	if err != nil {
		return nil, 0, err
	}
	ptrs := make([]*invoice.Invoice, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	r.populateCreatorNames(ctx, ptrs)
	return items, total, nil
}

func (r *InvoiceRepository) Update(ctx context.Context, inv *invoice.Invoice) error {
	return r.getDB(ctx).Save(inv).Error
}

func (r *InvoiceRepository) populateCreatorNames(ctx context.Context, items []*invoice.Invoice) {
	ids := make([]uint, 0, len(items))
	for _, inv := range items {
		if inv != nil && inv.CreatedBy != nil && *inv.CreatedBy > 0 {
			ids = append(ids, inv.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	names := fetchCreatorNamesByRowID(r.getDB(ctx), ctx, "invoices", ids)
	for _, inv := range items {
		if inv != nil {
			if name, ok := names[inv.ID]; ok {
				inv.CreatedByName = name
			}
		}
	}
}
