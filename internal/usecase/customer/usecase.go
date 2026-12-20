package customer

import (
	"context"
	"fmt"
	"strings"
	"time"

	domainCustomer "chawy-erp-api/internal/domain/customer"
	appErrors "chawy-erp-api/pkg/errors"
	"chawy-erp-api/pkg/province"
)

type CreateInput struct {
	Code          string
	Name          string
	ContactPerson string
	Phone         string
	Email         string
	Address       string
	Province      string
	TaxID         string
	Logo          string
	Channel       string
	CreatedBy     *uint
}

type UpdateInput struct {
	Name          string
	ContactPerson string
	Phone         string
	Email         string
	Address       string
	Province      string
	TaxID         string
	Logo          string
	Channel       string
	Status        string
}

// resolveProvince returns the explicit province when given, otherwise it
// derives one from the free-text address using the shared normalizer.
// Unknown stays empty so the API omits garbage instead of storing
// "ไม่ทราบจังหวัด".
func resolveProvince(explicit, address string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return p
	}
	p := province.NormalizeProvince(address, "")
	if p == province.UnknownProvince {
		return ""
	}
	return p
}

type Usecase interface {
	Create(ctx context.Context, input CreateInput) (*domainCustomer.Customer, error)
	GetByID(ctx context.Context, id uint) (*domainCustomer.Customer, error)
	List(ctx context.Context, query domainCustomer.Query) ([]domainCustomer.Customer, int64, error)
	Update(ctx context.Context, id uint, input UpdateInput) (*domainCustomer.Customer, error)
	Delete(ctx context.Context, id uint) error

	// Workspace endpoints (erp-web-v2) keep the historical backend behavior.
	ListForWorkspace(ctx context.Context, q domainCustomer.WorkspaceQuery) ([]domainCustomer.Customer, int64, error)
	CreateForWorkspace(ctx context.Context, in WorkspaceCreateInput) (*domainCustomer.Customer, error)
	SetStatusForWorkspace(ctx context.Context, id uint, status string) (*domainCustomer.Customer, error)
}

type customerUsecase struct {
	repo   domainCustomer.Repository
	wsRepo domainCustomer.WorkspaceRepository
}

func NewCustomerUsecase(repo domainCustomer.Repository) Usecase {
	uc := &customerUsecase{repo: repo}
	// The postgres repository also implements the workspace read contract;
	// probe it so the constructor signature stays compatible.
	if ws, ok := repo.(domainCustomer.WorkspaceRepository); ok {
		uc.wsRepo = ws
	}
	return uc
}

func (u *customerUsecase) Create(ctx context.Context, in CreateInput) (*domainCustomer.Customer, error) {
	code := in.Code
	if code == "" {
		code = fmt.Sprintf("CUST-%d", time.Now().UnixNano()%1000000)
	}

	c := &domainCustomer.Customer{
		Code:          code,
		Name:          in.Name,
		ContactPerson: in.ContactPerson,
		Phone:         in.Phone,
		Email:         in.Email,
		Address:       in.Address,
		Province:      resolveProvince(in.Province, in.Address),
		TaxID:         in.TaxID,
		Logo:          in.Logo,
		Channel:       in.Channel,
		Status:        "active",
		CreatedBy:     in.CreatedBy,
	}

	if err := u.repo.Create(ctx, c); err != nil {
		return nil, err
	}
	if c.CreatedBy != nil && *c.CreatedBy > 0 {
		if reloaded, err := u.repo.FindByID(ctx, c.ID); err == nil && reloaded != nil {
			return reloaded, nil
		}
	}
	return c, nil
}

func (u *customerUsecase) GetByID(ctx context.Context, id uint) (*domainCustomer.Customer, error) {
	c, err := u.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, appErrors.ErrNotFound
	}
	return c, nil
}

func (u *customerUsecase) List(ctx context.Context, query domainCustomer.Query) ([]domainCustomer.Customer, int64, error) {
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.Limit <= 0 || query.Limit > 100 {
		query.Limit = 20
	}
	return u.repo.FindAll(ctx, query)
}

func (u *customerUsecase) Update(ctx context.Context, id uint, in UpdateInput) (*domainCustomer.Customer, error) {
	c, err := u.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, appErrors.ErrNotFound
	}

	if in.Name != "" {
		c.Name = in.Name
	}
	if in.ContactPerson != "" {
		c.ContactPerson = in.ContactPerson
	}
	if in.Phone != "" {
		c.Phone = in.Phone
	}
	if in.Email != "" {
		c.Email = in.Email
	}
	if in.Address != "" {
		c.Address = in.Address
	}
	if in.Province != "" {
		c.Province = resolveProvince(in.Province, "")
	} else if in.Address != "" {
		// Address changed without an explicit province: re-derive it.
		c.Province = resolveProvince("", in.Address)
	}
	if in.TaxID != "" {
		c.TaxID = in.TaxID
	}
	if in.Logo != "" {
		c.Logo = in.Logo
	}
	if in.Channel != "" {
		c.Channel = in.Channel
	}
	if in.Status != "" {
		c.Status = in.Status
	}

	if err := u.repo.Update(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (u *customerUsecase) Delete(ctx context.Context, id uint) error {
	c, err := u.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if c == nil {
		return appErrors.ErrNotFound
	}
	return u.repo.Delete(ctx, id)
}
