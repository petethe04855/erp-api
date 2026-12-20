package stock

import (
	"context"
	"fmt"
	"sort"
	"strings"

	domainSKU "chawy-erp-api/internal/domain/sku"
	domainStock "chawy-erp-api/internal/domain/stock"
	"chawy-erp-api/pkg/database"
	appErrors "chawy-erp-api/pkg/errors"
)

type AdjustInput struct {
	SKUID         uint
	SKUCode       string
	WarehouseID   uint
	Type          domainStock.MovementType
	Quantity      int
	ReferenceType string
	ReferenceID   string
	Note          string
}

type Usecase interface {
	GetStock(ctx context.Context, skuID, warehouseID uint) (*domainStock.Stock, error)
	ListStock(ctx context.Context, query domainStock.Query) ([]domainStock.Stock, int64, error)
	ListStockBySKU(ctx context.Context, query domainStock.StockBySKUQuery) ([]domainStock.StockBySKU, int64, error)
	AdjustStock(ctx context.Context, input AdjustInput) (*domainStock.Stock, error)
	// AdjustBySKU applies multi-line physical-count adjustments keyed by SKU code.
	AdjustBySKU(ctx context.Context, input AdjustBySKUInput) error
	GetMovements(ctx context.Context, skuID uint, page, limit int) ([]domainStock.StockMovement, int64, error)
}

type stockUsecase struct {
	repo    domainStock.Repository
	skuRepo SKUResolver
	txMgr   database.TxManager
}

func NewStockUsecase(repo domainStock.Repository) Usecase {
	return &stockUsecase{repo: repo}
}

// NewStockUsecaseWithTx allows wiring a transaction manager so adjustments
// and their movement records commit atomically (FULL-08).
func NewStockUsecaseWithTx(repo domainStock.Repository, txMgr database.TxManager) Usecase {
	return &stockUsecase{repo: repo, txMgr: txMgr}
}

// NewStockUsecaseWithDeps wires the stock repository, SKU resolver, and transaction manager.
func NewStockUsecaseWithDeps(repo domainStock.Repository, skuRepo SKUResolver, txMgr database.TxManager) Usecase {
	return &stockUsecase{repo: repo, skuRepo: skuRepo, txMgr: txMgr}
}

func (u *stockUsecase) GetStock(ctx context.Context, skuID, warehouseID uint) (*domainStock.Stock, error) {
	if warehouseID == 0 {
		warehouseID = 1
	}
	stock, err := u.repo.GetBySKUID(ctx, skuID, warehouseID)
	if err != nil {
		return nil, err
	}
	if stock == nil {
		return &domainStock.Stock{
			SKUID:        skuID,
			WarehouseID:  warehouseID,
			Quantity:     0,
			AvailableQty: 0,
		}, nil
	}
	return stock, nil
}

func (u *stockUsecase) ListStock(ctx context.Context, query domainStock.Query) ([]domainStock.Stock, int64, error) {
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.Limit <= 0 || query.Limit > 100 {
		query.Limit = 20
	}
	return u.repo.FindAll(ctx, query)
}

func (u *stockUsecase) ListStockBySKU(ctx context.Context, query domainStock.StockBySKUQuery) ([]domainStock.StockBySKU, int64, error) {
	if query.Page <= 0 {
		query.Page = 1
	}
	// Note: if limit is <= 0, FindAllBySKU fetches without pagination limit (e.g. for complete dropdowns),
	// or up to a maximum safety threshold if requested.
	if query.Limit > 1000 {
		query.Limit = 1000
	}
	return u.repo.FindAllBySKU(ctx, query)
}

func (u *stockUsecase) AdjustStock(ctx context.Context, input AdjustInput) (*domainStock.Stock, error) {
	if input.WarehouseID == 0 {
		input.WarehouseID = 1
	}
	if input.Quantity < 0 {
		return nil, appErrors.NewAppError("INVALID_QUANTITY", "Quantity cannot be negative", 400)
	}

	if u.txMgr != nil {
		var result *domainStock.Stock
		err := u.txMgr.Transaction(ctx, func(txCtx context.Context) error {
			stock, txErr := u.adjustInTx(txCtx, input)
			if txErr != nil {
				return txErr
			}
			result = stock
			return nil
		})
		if err != nil {
			return nil, err
		}
		return result, nil
	}
	return u.adjustInTx(ctx, input)
}

// adjustInTx performs the adjustment and movement write under one stock-row
// lock, refusing any outcome that would drop available below zero (FULL-08).
func (u *stockUsecase) adjustInTx(ctx context.Context, input AdjustInput) (*domainStock.Stock, error) {
	if input.WarehouseID == 0 {
		input.WarehouseID = 1
	}

	currentStock, err := u.repo.GetBySKUIDForUpdate(ctx, input.SKUID, input.WarehouseID)
	if err != nil {
		return nil, err
	}
	if currentStock == nil {
		currentStock = &domainStock.Stock{
			SKUID:       input.SKUID,
			WarehouseID: input.WarehouseID,
			Quantity:    0,
			ReservedQty: 0,
		}
	}

	var delta int
	switch input.Type {
	case domainStock.MovementOut:
		if currentStock.AvailableQty < input.Quantity {
			return nil, appErrors.ErrInsufficientStock
		}
		delta = -input.Quantity
	case domainStock.MovementIn:
		delta = input.Quantity
	case domainStock.MovementAdjust:
		// FULL-08: a physical count must never dip below what is already
		// reserved for open orders.
		newQty := input.Quantity
		if newQty < currentStock.ReservedQty {
			return nil, appErrors.NewAppError(
				"BELOW_RESERVED",
				fmt.Sprintf("Adjusted quantity (%d) cannot be lower than reserved quantity (%d)", newQty, currentStock.ReservedQty),
				400,
			)
		}
		delta = newQty - currentStock.Quantity
	default:
		return nil, appErrors.NewAppError("INVALID_MOVEMENT_TYPE", "Unsupported stock movement type", 400)
	}

	updatedStock, err := u.repo.UpdateQuantity(ctx, input.SKUID, input.WarehouseID, delta)
	if err != nil {
		return nil, err
	}

	movement := &domainStock.StockMovement{
		SKUID:         input.SKUID,
		SKUCode:       input.SKUCode,
		WarehouseID:   input.WarehouseID,
		Type:          input.Type,
		Quantity:      input.Quantity,
		BeforeQty:     currentStock.Quantity,
		AfterQty:      updatedStock.Quantity,
		ReferenceType: input.ReferenceType,
		ReferenceID:   input.ReferenceID,
		Note:          input.Note,
	}
	if err := u.repo.CreateMovement(ctx, movement); err != nil {
		return nil, err
	}

	return updatedStock, nil
}

func (u *stockUsecase) GetMovements(ctx context.Context, skuID uint, page, limit int) ([]domainStock.StockMovement, int64, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return u.repo.GetMovements(ctx, skuID, page, limit)
}

// SKUResolver looks up SKUs by their code (case-insensitive caller side).
type SKUResolver interface {
	FindBySKU(ctx context.Context, skuCode string) (*domainSKU.SKU, error)
}

// AdjustBySKULine is one line of a physical-count style adjustment submitted
// by SKU code with the counted (actual) quantity.
type AdjustBySKULine struct {
	SKU       string
	ActualQty int
}

// AdjustBySKUInput is a multi-line manual stock adjustment keyed by SKU code.
type AdjustBySKUInput struct {
	Note  string
	Items []AdjustBySKULine
}

// AdjustBySKU applies a physical-count adjustment per SKU line inside one
// transaction. Semantics match the previous workspace-handler workflow: the
// counted quantity becomes the new on-hand quantity (never below reserved),
// an ADJUST movement records the delta, and missing stock rows are
// initialized. All lines commit together or not at all.
func (u *stockUsecase) AdjustBySKU(ctx context.Context, input AdjustBySKUInput) error {
	if u.skuRepo == nil {
		return appErrors.NewAppError("SKU_RESOLVER_MISSING", "SKU resolver is not configured", 500)
	}
	if len(input.Items) == 0 {
		return appErrors.NewAppError("EMPTY_ADJUSTMENT", "Items cannot be empty", 400)
	}

	run := func(ctx context.Context) error {
		sortedLines := make([]AdjustBySKULine, len(input.Items))
		copy(sortedLines, input.Items)
		sort.Slice(sortedLines, func(i, j int) bool {
			return strings.ToUpper(strings.TrimSpace(sortedLines[i].SKU)) < strings.ToUpper(strings.TrimSpace(sortedLines[j].SKU))
		})

		for _, line := range sortedLines {
			if line.ActualQty < 0 {
				return appErrors.NewAppError("INVALID_QUANTITY",
					fmt.Sprintf("actual quantity for SKU %s cannot be negative (%d)", line.SKU, line.ActualQty), 400)
			}
			skuCode := strings.ToUpper(strings.TrimSpace(line.SKU))
			s, err := u.skuRepo.FindBySKU(ctx, skuCode)
			if err != nil {
				return fmt.Errorf("failed to resolve SKU %s: %w", line.SKU, err)
			}
			if s == nil {
				return appErrors.NewAppError("SKU_NOT_FOUND", fmt.Sprintf("SKU %s not found", line.SKU), 400)
			}
			if _, err := u.adjustInTx(ctx, AdjustInput{
				SKUID:         s.ID,
				SKUCode:       s.SKU,
				WarehouseID:   1,
				Type:          domainStock.MovementAdjust,
				Quantity:      line.ActualQty,
				ReferenceType: "MANUAL_ADJUSTMENT",
				Note:          input.Note,
			}); err != nil {
				return err
			}
		}
		return nil
	}

	if u.txMgr != nil {
		return u.txMgr.Transaction(ctx, run)
	}
	return run(ctx)
}
