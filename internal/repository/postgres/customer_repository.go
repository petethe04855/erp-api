package postgres

import (
	"context"
	"errors"

	"chawy-erp-api/internal/domain/customer"
	"chawy-erp-api/pkg/database"

	"gorm.io/gorm"
)

type CustomerRepository struct {
	db *gorm.DB
}

func NewCustomerRepository(db *gorm.DB) customer.Repository {
	return &CustomerRepository{db: db}
}

func (r *CustomerRepository) getDB(ctx context.Context) *gorm.DB {
	return database.GetDBFromContext(ctx, r.db)
}

func (r *CustomerRepository) Create(ctx context.Context, c *customer.Customer) error {
	return r.getDB(ctx).Create(c).Error
}

func (r *CustomerRepository) FindByID(ctx context.Context, id uint) (*customer.Customer, error) {
	var c customer.Customer
	err := r.getDB(ctx).First(&c, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r.populateCreatorNames(ctx, []*customer.Customer{&c})
	return &c, nil
}

func (r *CustomerRepository) FindByCode(ctx context.Context, code string) (*customer.Customer, error) {
	var c customer.Customer
	err := r.getDB(ctx).Where("code = ?", code).First(&c).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r.populateCreatorNames(ctx, []*customer.Customer{&c})
	return &c, nil
}

func (r *CustomerRepository) FindAll(ctx context.Context, q customer.Query) ([]customer.Customer, int64, error) {
	var items []customer.Customer
	var total int64

	tx := r.getDB(ctx).Model(&customer.Customer{})

	if q.Search != "" {
		pat := likePattern(q.Search)
		tx = tx.Where("name ILIKE ? ESCAPE '\\' OR phone ILIKE ? ESCAPE '\\' OR email ILIKE ? ESCAPE '\\' OR code ILIKE ? ESCAPE '\\'", pat, pat, pat, pat)
	}
	if q.Channel != "" {
		tx = tx.Where("channel = ?", q.Channel)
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
	ptrs := make([]*customer.Customer, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	r.populateCreatorNames(ctx, ptrs)
	return items, total, nil
}

func (r *CustomerRepository) Update(ctx context.Context, c *customer.Customer) error {
	return r.getDB(ctx).Save(c).Error
}

func (r *CustomerRepository) Delete(ctx context.Context, id uint) error {
	return r.getDB(ctx).Delete(&customer.Customer{}, id).Error
}

func (r *CustomerRepository) FindAllForWorkspace(ctx context.Context, q customer.WorkspaceQuery) ([]customer.Customer, int64, error) {
	var items []customer.Customer
	var total int64

	query := r.getDB(ctx).Model(&customer.Customer{})

	if q.Search != "" {
		s := likePattern(q.Search)
		query = query.Where("name ILIKE ? ESCAPE '\\' OR email ILIKE ? ESCAPE '\\' OR phone ILIKE ? ESCAPE '\\' OR contact_person ILIKE ? ESCAPE '\\'", s, s, s, s)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Offset(calcOffset(q.Page, q.Limit)).Limit(q.Limit).Order("id DESC").Find(&items).Error; err != nil {
		return nil, 0, err
	}
	ptrs := make([]*customer.Customer, len(items))
	for i := range items {
		ptrs[i] = &items[i]
	}
	r.populateCreatorNames(ctx, ptrs)

	return items, total, nil
}

func (r *CustomerRepository) populateCreatorNames(ctx context.Context, items []*customer.Customer) {
	ids := make([]uint, 0, len(items))
	for _, c := range items {
		if c != nil && c.CreatedBy != nil && *c.CreatedBy > 0 {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	names := fetchCreatorNamesByRowID(r.getDB(ctx), ctx, "customers", ids)
	for _, c := range items {
		if c != nil {
			if name, ok := names[c.ID]; ok {
				c.CreatedByName = name
			}
		}
	}
}
