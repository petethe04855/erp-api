package invoice

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	domainCustomer "chawy-erp-api/internal/domain/customer"
	domainInvoice "chawy-erp-api/internal/domain/invoice"
	domainOrder "chawy-erp-api/internal/domain/order"
	domainSeq "chawy-erp-api/internal/domain/sequence"
	usecaseSeq "chawy-erp-api/internal/usecase/sequence"
	"chawy-erp-api/pkg/database"
	appErrors "chawy-erp-api/pkg/errors"
)

type CreateInvoiceFromOrderInput struct {
	OrderID   uint
	CreatedBy *uint
}

type MarkPaidInput struct {
	InvoiceID     uint
	Amount        float64
	PaymentMethod string
}

type Usecase interface {
	CreateFromOrder(ctx context.Context, in CreateInvoiceFromOrderInput) (*domainInvoice.Invoice, error)
	// CreateFromSalesOrderRef creates (or returns) the invoice for a sales
	// order referenced by document number or id. The bool reports whether an
	// invoice already existed.
	CreateFromSalesOrderRef(ctx context.Context, soRef string, createdBy ...*uint) (*domainInvoice.Invoice, bool, error)
	GetByID(ctx context.Context, id uint) (*domainInvoice.Invoice, error)
	List(ctx context.Context, q domainInvoice.Query) ([]domainInvoice.Invoice, int64, error)
	MarkAsPaid(ctx context.Context, in MarkPaidInput) (*domainInvoice.Invoice, error)
	GetInvoiceDetailForPDF(ctx context.Context, id uint) (*domainInvoice.Invoice, *domainOrder.Order, *domainCustomer.Customer, error)
}

type invoiceUsecase struct {
	invRepo      domainInvoice.Repository
	orderRepo    domainOrder.Repository
	customerRepo domainCustomer.Repository
	txMgr        database.TxManager
	seqUsecase   usecaseSeq.Usecase
}

func NewInvoiceUsecase(invRepo domainInvoice.Repository, orderRepo domainOrder.Repository, seqUsecase ...usecaseSeq.Usecase) Usecase {
	var su usecaseSeq.Usecase
	if len(seqUsecase) > 0 {
		su = seqUsecase[0]
	}
	return &invoiceUsecase{
		invRepo:    invRepo,
		orderRepo:  orderRepo,
		seqUsecase: su,
	}
}

// NewInvoiceUsecaseWithTx wires a transaction manager so payment reads and
// writes are serialized per invoice row (FULL-18).
func NewInvoiceUsecaseWithTx(invRepo domainInvoice.Repository, orderRepo domainOrder.Repository, txMgr database.TxManager, seqUsecase ...usecaseSeq.Usecase) Usecase {
	var su usecaseSeq.Usecase
	if len(seqUsecase) > 0 {
		su = seqUsecase[0]
	}
	return &invoiceUsecase{
		invRepo:    invRepo,
		orderRepo:  orderRepo,
		txMgr:      txMgr,
		seqUsecase: su,
	}
}

func NewInvoiceUsecaseWithCustomer(invRepo domainInvoice.Repository, orderRepo domainOrder.Repository, customerRepo domainCustomer.Repository, txMgr database.TxManager, seqUsecase ...usecaseSeq.Usecase) Usecase {
	var su usecaseSeq.Usecase
	if len(seqUsecase) > 0 {
		su = seqUsecase[0]
	}
	return &invoiceUsecase{
		invRepo:      invRepo,
		orderRepo:    orderRepo,
		customerRepo: customerRepo,
		txMgr:        txMgr,
		seqUsecase:   su,
	}
}

func (u *invoiceUsecase) SetCustomerRepo(repo domainCustomer.Repository) {
	u.customerRepo = repo
}

func (u *invoiceUsecase) GetInvoiceDetailForPDF(ctx context.Context, id uint) (*domainInvoice.Invoice, *domainOrder.Order, *domainCustomer.Customer, error) {
	inv, err := u.invRepo.FindByID(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if inv == nil {
		return nil, nil, nil, appErrors.ErrNotFound
	}

	var orderItem *domainOrder.Order
	var cust *domainCustomer.Customer
	if inv.OrderID != nil && *inv.OrderID > 0 {
		orderItem, _ = u.orderRepo.FindByID(ctx, *inv.OrderID)
		if orderItem != nil && orderItem.CustomerID > 0 && u.customerRepo != nil {
			cust, _ = u.customerRepo.FindByID(ctx, orderItem.CustomerID)
		}
	}

	return inv, orderItem, cust, nil
}

func (u *invoiceUsecase) CreateFromOrder(ctx context.Context, in CreateInvoiceFromOrderInput) (*domainInvoice.Invoice, error) {
	var created *domainInvoice.Invoice
	run := func(txCtx context.Context) error {
		orderItem, err := u.orderRepo.FindByIDForUpdate(txCtx, in.OrderID)
		if err != nil {
			return err
		}
		if orderItem == nil {
			return appErrors.ErrNotFound
		}

		// Idempotency: If an invoice already exists for this order, return it
		existing, err := u.invRepo.FindByOrderID(txCtx, orderItem.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			created = existing
			return nil
		}

		invNo := fmt.Sprintf("INV-%s-%04d", time.Now().Format("2006/01/02"), time.Now().UnixNano()%10000)
		if u.seqUsecase != nil {
			if genNo, err := u.seqUsecase.Generate(txCtx, string(domainSeq.TypeInvoice), nil); err == nil && genNo != "" {
				invNo = genNo
			}
		}
		dueDate := time.Now().AddDate(0, 0, 30)

		inv := &domainInvoice.Invoice{
			InvoiceNo:    invNo,
			OrderID:      &orderItem.ID,
			OrderNo:      orderItem.OrderNo,
			CustomerID:   orderItem.CustomerID,
			CustomerName: orderItem.CustomerName,
			Amount:       orderItem.TotalAmount,
			PaidAmount:   0,
			Status:       domainInvoice.StatusUnpaid,
			DueDate:      &dueDate,
			CreatedBy:    in.CreatedBy,
		}

		if err := u.invRepo.Create(txCtx, inv); err != nil {
			return err
		}
		if inv.CreatedBy != nil && *inv.CreatedBy > 0 {
			if reloaded, err := u.invRepo.FindByID(txCtx, inv.ID); err == nil && reloaded != nil {
				created = reloaded
				return nil
			}
		}
		created = inv
		return nil
	}

	if u.txMgr != nil {
		if err := u.txMgr.Transaction(ctx, run); err != nil {
			return nil, err
		}
		return created, nil
	}
	if err := run(ctx); err != nil {
		return nil, err
	}
	return created, nil
}

// CreateFromSalesOrderRef creates (or returns) the invoice for a sales order
// referenced by document number or id. The bool reports whether an invoice
// already existed.
func (u *invoiceUsecase) CreateFromSalesOrderRef(ctx context.Context, soRef string, createdBy ...*uint) (*domainInvoice.Invoice, bool, error) {
	ord, err := u.orderRepo.FindByRef(ctx, soRef)
	if err != nil {
		return nil, false, err
	}
	if ord == nil {
		if id, parseErr := strconv.ParseUint(soRef, 10, 32); parseErr == nil {
			ord, err = u.orderRepo.FindByID(ctx, uint(id))
			if err != nil {
				return nil, false, err
			}
		}
	}
	if ord == nil {
		return nil, false, appErrors.NewAppError("ORDER_NOT_FOUND", "Sales order not found", 404)
	}

	existing, err := u.invRepo.FindByOrderRef(ctx, ord.ID, ord.OrderNo)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		return existing, true, nil
	}

	var creatorID *uint
	if len(createdBy) > 0 {
		creatorID = createdBy[0]
	}

	inv, err := u.CreateFromOrder(ctx, CreateInvoiceFromOrderInput{OrderID: ord.ID, CreatedBy: creatorID})
	if err != nil {
		return nil, false, err
	}
	return inv, false, nil
}

func (u *invoiceUsecase) GetByID(ctx context.Context, id uint) (*domainInvoice.Invoice, error) {
	inv, err := u.invRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if inv == nil {
		return nil, appErrors.ErrNotFound
	}
	return inv, nil
}

func (u *invoiceUsecase) List(ctx context.Context, q domainInvoice.Query) ([]domainInvoice.Invoice, int64, error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Limit <= 0 || q.Limit > 100 {
		q.Limit = 20
	}
	return u.invRepo.FindAll(ctx, q)
}

func (u *invoiceUsecase) MarkAsPaid(ctx context.Context, in MarkPaidInput) (*domainInvoice.Invoice, error) {
	if in.Amount < 0 {
		return nil, appErrors.NewAppError("INVALID_AMOUNT", "Payment amount cannot be negative", 400)
	}

	var result *domainInvoice.Invoice

	run := func(ctx context.Context) error {
		// Lock the invoice row so concurrent payments cannot read the same
		// PaidAmount snapshot and overwrite each other (FULL-18).
		inv, err := u.invRepo.FindByIDForUpdate(ctx, in.InvoiceID)
		if err != nil {
			return err
		}
		if inv == nil {
			return appErrors.ErrNotFound
		}
		if inv.Status == domainInvoice.StatusPaid {
			return appErrors.NewAppError("ALREADY_PAID", "Invoice is already fully paid", 400)
		}

		payAmount := in.Amount
		if payAmount == 0 {
			// If no amount was specified (0), pay the remaining unpaid balance in full
			remaining := math.Round((inv.Amount-inv.PaidAmount)*100) / 100
			if remaining <= 0 {
				return appErrors.NewAppError("ALREADY_PAID", "Invoice has no remaining unpaid balance", 400)
			}
			payAmount = remaining
		}

		newPaidTotal := math.Round((inv.PaidAmount+payAmount)*100) / 100
		if newPaidTotal >= inv.Amount-0.005 {
			inv.Status = domainInvoice.StatusPaid
			inv.PaidAmount = inv.Amount
			now := time.Now()
			inv.PaidAt = &now
		} else {
			inv.Status = domainInvoice.StatusPartiallyPaid
			inv.PaidAmount = newPaidTotal
		}

		inv.PaymentMethod = in.PaymentMethod
		if inv.PaymentMethod == "" {
			inv.PaymentMethod = "Bank Transfer"
		}

		if err := u.invRepo.Update(ctx, inv); err != nil {
			return err
		}

		result = inv
		return nil
	}

	if u.txMgr != nil {
		if err := u.txMgr.Transaction(ctx, run); err != nil {
			return nil, err
		}
	} else {
		if err := run(ctx); err != nil {
			return nil, err
		}
	}

	return result, nil
}
