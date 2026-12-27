package purchasing_test

import (
	"context"
	"errors"
	"testing"

	domainPurchasing "chawy-erp-api/internal/domain/purchasing"
	domainSKU "chawy-erp-api/internal/domain/sku"
	domainStock "chawy-erp-api/internal/domain/stock"
	usecasePurchasing "chawy-erp-api/internal/usecase/purchasing"
	appErrors "chawy-erp-api/pkg/errors"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wsPurchRepo wraps the shared fake with supplier bookkeeping so the workspace
// purchase-order flow (resolve / create supplier) can be exercised.
type wsPurchRepo struct {
	*fakePurchRepo
	suppliers      map[string]*domainPurchasing.Supplier
	nextSupID      uint
	pos            map[uint]*domainPurchasing.PurchaseOrder
	nextPOID       uint
	movements      []domainStock.StockMovement
	voidedIDs      map[uint]bool
	lastIssueQuery domainPurchasing.GoodsIssueQuery
}

func newWSRepo() *wsPurchRepo {
	return &wsPurchRepo{
		fakePurchRepo: &fakePurchRepo{pos: map[uint]*domainPurchasing.PurchaseOrder{}},
		suppliers:     map[string]*domainPurchasing.Supplier{},
		pos:           map[uint]*domainPurchasing.PurchaseOrder{},
		voidedIDs:     map[uint]bool{},
		nextSupID:     1,
		nextPOID:      1,
	}
}

func (f *wsPurchRepo) FindSupplierByID(ctx context.Context, id uint) (*domainPurchasing.Supplier, error) {
	for _, s := range f.suppliers {
		if s.ID == id {
			cp := *s
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *wsPurchRepo) FindAllSuppliers(ctx context.Context, q domainPurchasing.SupplierQuery) ([]domainPurchasing.Supplier, int64, error) {
	var out []domainPurchasing.Supplier
	for _, s := range f.suppliers {
		out = append(out, *s)
	}
	return out, int64(len(out)), nil
}

func (f *wsPurchRepo) CreateSupplier(ctx context.Context, s *domainPurchasing.Supplier) error {
	s.ID = f.nextSupID
	f.nextSupID++
	cp := *s
	f.suppliers[s.Name] = &cp
	return nil
}

func (f *wsPurchRepo) CreatePO(ctx context.Context, po *domainPurchasing.PurchaseOrder) error {
	po.ID = f.nextPOID
	f.nextPOID++
	cp := *po
	f.pos[po.ID] = &cp
	return nil
}

func (f *wsPurchRepo) UpdatePO(ctx context.Context, po *domainPurchasing.PurchaseOrder) error {
	if stored, ok := f.pos[po.ID]; ok {
		stored.Status = po.Status
		stored.UpdatedAt = po.UpdatedAt
	}
	return nil
}

func (f *wsPurchRepo) FindPOByID(ctx context.Context, id uint) (*domainPurchasing.PurchaseOrder, error) {
	if po, ok := f.pos[id]; ok {
		cp := *po
		return &cp, nil
	}
	return nil, nil
}

func (f *wsPurchRepo) FindPOByIDForUpdate(ctx context.Context, id uint) (*domainPurchasing.PurchaseOrder, error) {
	return f.FindPOByID(ctx, id)
}

func (f *wsPurchRepo) FindAllGoodsIssues(ctx context.Context, q domainPurchasing.GoodsIssueQuery) ([]domainStock.StockMovement, int64, error) {
	f.lastIssueQuery = q
	out := make([]domainStock.StockMovement, 0, len(f.movements))
	out = append(out, f.movements...)
	return out, int64(len(out)), nil
}

func (f *wsPurchRepo) FindGoodsIssueByID(ctx context.Context, id uint) (*domainStock.StockMovement, error) {
	for _, m := range f.movements {
		if m.ID == id {
			cp := m
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *wsPurchRepo) FindGoodsIssueByIDForUpdate(ctx context.Context, id uint) (*domainStock.StockMovement, error) {
	return f.FindGoodsIssueByID(ctx, id)
}

func (f *wsPurchRepo) FindVoidedGoodsIssueIDs(ctx context.Context, ids []uint) (map[uint]bool, error) {
	res := make(map[uint]bool)
	for _, id := range ids {
		if f.voidedIDs[id] {
			res[id] = true
		}
	}
	return res, nil
}

func (f *wsPurchRepo) UpdateGoodsIssueMetadata(ctx context.Context, id uint, refType, refID, note string) error {
	for i := range f.movements {
		if f.movements[i].ID == id {
			f.movements[i].ReferenceType = refType
			f.movements[i].ReferenceID = refID
			f.movements[i].Note = note
			return nil
		}
	}
	return nil
}

func (f *wsPurchRepo) UpdateGoodsIssue(ctx context.Context, m *domainStock.StockMovement) error {
	for i := range f.movements {
		if f.movements[i].ID == m.ID {
			f.movements[i] = *m
			return nil
		}
	}
	return nil
}

// Creating a purchase order from the workspace screen resolves (or registers)
// the supplier by name and computes totals / ETA on the backend.
func TestCreatePurchaseOrder_ResolvesSupplierAndComputesTotals(t *testing.T) {
	repo := newWSRepo()
	existing := &domainPurchasing.Supplier{ID: 7, Name: "ACME", Status: "active"}
	repo.suppliers["acme"] = existing
	repo.suppliers["ACME"] = existing

	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	po, err := uc.CreatePurchaseOrder(context.Background(), usecasePurchasing.CreatePurchaseOrderInput{
		Supplier: "ACME",
		Note:     "restock",
		Items: []usecasePurchasing.CreatePurchaseOrderItem{
			{SKU: "SKU-A", Name: "A", Quantity: 4, UnitCost: 25},
			{SKU: "SKU-B", Name: "B", Qty: 2, UnitCost: 10},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, uint(7), po.SupplierID)
	assert.Equal(t, "ACME", po.SupplierName)
	assert.Equal(t, domainPurchasing.StatusPending, po.Status)
	assert.Equal(t, float64(25*4+10*2), po.TotalAmount)
	require.Len(t, po.Items, 2)
	assert.Equal(t, 4, po.Items[0].Quantity)
	assert.Equal(t, 2, po.Items[1].Quantity) // falls back to qty when quantity missing
	// Default ETA is computed on the backend (7 days); with no explicit
	// etaDate nothing is appended to the note (original behaviour).
	assert.Equal(t, "restock", po.Note)
	assert.NotEmpty(t, po.ETADate)
	assert.NotEmpty(t, po.ETADate)
	assert.NotEmpty(t, po.PONo)
	require.Len(t, repo.pos, 1)
}

// An explicit etaDate is mirrored into the note with the ETA: prefix.
func TestCreatePurchaseOrder_ExplicitETAGoesIntoNote(t *testing.T) {
	repo := newWSRepo()
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	po, err := uc.CreatePurchaseOrder(context.Background(), usecasePurchasing.CreatePurchaseOrderInput{
		Supplier: "ACME",
		Note:     "restock",
		ETADate:  "2026-12-01",
		Items:    []usecasePurchasing.CreatePurchaseOrderItem{{SKU: "SKU-A", Quantity: 1, UnitCost: 5}},
	})
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01", po.ETADate)
	assert.Equal(t, "restock ETA:2026-12-01", po.Note)
}

// A supplier given only by name is created with an auto code.
func TestCreatePurchaseOrder_CreatesNewSupplier(t *testing.T) {
	repo := newWSRepo()
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	po, err := uc.CreatePurchaseOrder(context.Background(), usecasePurchasing.CreatePurchaseOrderInput{
		Supplier: "NEW SUP",
		Items:    []usecasePurchasing.CreatePurchaseOrderItem{{SKU: "SKU-A", Quantity: 1, UnitCost: 5}},
	})
	require.NoError(t, err)
	assert.Equal(t, uint(1), po.SupplierID)
	assert.Equal(t, "NEW SUP", po.SupplierName)
	assert.Contains(t, repo.suppliers, "NEW SUP")
}

// Validation failures keep the historical messages.
func TestCreatePurchaseOrder_Validation(t *testing.T) {
	repo := newWSRepo()
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	// No items
	_, err := uc.CreatePurchaseOrder(context.Background(), usecasePurchasing.CreatePurchaseOrderInput{})
	var appErr *appErrors.AppError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 400, appErr.StatusCode)
	assert.Equal(t, "Purchase order must contain at least one item", appErr.Message)

	// Non-positive quantity
	_, err = uc.CreatePurchaseOrder(context.Background(), usecasePurchasing.CreatePurchaseOrderInput{
		Items: []usecasePurchasing.CreatePurchaseOrderItem{{SKU: "SKU-A", Quantity: 0, UnitCost: 5}},
	})
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, "Item quantity for SKU SKU-A must be greater than 0", appErr.Message)

	// Negative unit cost
	_, err = uc.CreatePurchaseOrder(context.Background(), usecasePurchasing.CreatePurchaseOrderInput{
		Items: []usecasePurchasing.CreatePurchaseOrderItem{{SKU: "SKU-A", Quantity: 1, UnitCost: -1}},
	})
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, "Item unit cost for SKU SKU-A cannot be negative", appErr.Message)

	// Nothing was persisted
	assert.Len(t, repo.pos, 0)
}

// Updating a missing PO keeps the historical 404 message.
func TestUpdatePOStatus_NotFound(t *testing.T) {
	repo := newWSRepo()
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	_, err := uc.UpdatePOStatus(context.Background(), 99, "APPROVED")
	var appErr *appErrors.AppError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 404, appErr.StatusCode)
	assert.Equal(t, "Purchase order not found", appErr.Message)
}

// A real status change upper-cases the value and persists it.
func TestUpdatePOStatus_AppliesUppercaseStatus(t *testing.T) {
	repo := newWSRepo()
	repo.pos[1] = &domainPurchasing.PurchaseOrder{ID: 1, PONo: "PO-TEST-10", Status: domainPurchasing.StatusPending}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	po, err := uc.UpdatePOStatus(context.Background(), 1, "approved")
	require.NoError(t, err)
	assert.Equal(t, domainPurchasing.StatusApproved, po.Status)
	assert.Equal(t, domainPurchasing.StatusApproved, repo.pos[1].Status)
}

// List/Get passthroughs keep the workspace list clamping and messages.
func TestListGoodsIssues_ClampsAndReturns(t *testing.T) {
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{ID: 1, SKUCode: "SKU-A", Quantity: 2, Type: domainStock.MovementOut},
	}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}},
		&fakeStockRepoP{stocks: map[uint]*domainStock.Stock{}}, inlineTxMgrP{})

	items, total, err := uc.ListGoodsIssues(context.Background(), domainPurchasing.GoodsIssueQuery{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, items, 1)
	assert.Equal(t, 1, repo.lastIssueQuery.Page)
	assert.Equal(t, 50, repo.lastIssueQuery.Limit)

	m, err := uc.GetGoodsIssue(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, "SKU-A", m.SKUCode)

	_, err = uc.GetGoodsIssue(context.Background(), 404)
	var appErr *appErrors.AppError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 404, appErr.StatusCode)
	assert.Equal(t, "Goods issue not found", appErr.Message)
}

func TestVoidGoodsIssue_RestoresStockAndRecordsReversal(t *testing.T) {
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{
			ID:            42,
			SKUID:         100,
			SKUCode:       "SKU-A",
			WarehouseID:   1,
			Type:          domainStock.MovementOut,
			Quantity:      4,
			ReferenceType: "Manual",
			Note:          "wrong qty",
		},
	}
	stockRepo := &fakeStockRepoP{stocks: map[uint]*domainStock.Stock{
		100: {SKUID: 100, WarehouseID: 1, Quantity: 6, AvailableQty: 6},
	}}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}}, stockRepo, inlineTxMgrP{})

	rev, err := uc.VoidGoodsIssue(context.Background(), 42, "คีย์จำนวนผิด")
	require.NoError(t, err)
	require.NotNil(t, rev)
	assert.Equal(t, 10, stockRepo.stocks[100].Quantity)
	assert.Equal(t, 10, stockRepo.stocks[100].AvailableQty)
	assert.Equal(t, domainStock.MovementIn, rev.Type)
	assert.Equal(t, 4, rev.Quantity)
	assert.Equal(t, 6, rev.BeforeQty)
	assert.Equal(t, 10, rev.AfterQty)
	assert.Equal(t, domainPurchasing.GoodsIssueVoidRefType, rev.ReferenceType)
	assert.Equal(t, "42", rev.ReferenceID)
	assert.Contains(t, rev.Note, "คีย์จำนวนผิด")
}

func TestVoidGoodsIssue_RejectsNonManualAndDoubleVoid(t *testing.T) {
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{
			ID:            10,
			SKUID:         100,
			SKUCode:       "SKU-A",
			WarehouseID:   1,
			Type:          domainStock.MovementOut,
			Quantity:      2,
			ReferenceType: "BOOTH_SALE",
		},
		{
			ID:            11,
			SKUID:         100,
			SKUCode:       "SKU-A",
			WarehouseID:   1,
			Type:          domainStock.MovementOut,
			Quantity:      2,
			ReferenceType: "MANUAL_ISSUE",
		},
	}
	repo.voidedIDs[11] = true

	stockRepo := &fakeStockRepoP{stocks: map[uint]*domainStock.Stock{
		100: {SKUID: 100, WarehouseID: 1, Quantity: 10, AvailableQty: 10},
	}}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}}, stockRepo, inlineTxMgrP{})

	// Non-manual movement must be rejected with 400
	_, err := uc.VoidGoodsIssue(context.Background(), 10, "test")
	var appErr *appErrors.AppError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 400, appErr.StatusCode)
	assert.Equal(t, "GOODS_ISSUE_NOT_VOIDABLE", appErr.Code)

	// Already-voided movement must be rejected with 409
	_, err = uc.VoidGoodsIssue(context.Background(), 11, "test")
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 409, appErr.StatusCode)
	assert.Equal(t, "GOODS_ISSUE_ALREADY_VOIDED", appErr.Code)

	// Stock must remain untouched
	assert.Equal(t, 10, stockRepo.stocks[100].Quantity)
	assert.Empty(t, stockRepo.movements)
}

func TestIsVoidableGoodsIssue(t *testing.T) {
	lotID := uint(7)
	cases := []struct {
		name string
		m    *domainStock.StockMovement
		want bool
	}{
		{
			name: "manual without lot",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 2, ReferenceType: "MANUAL_ISSUE"},
			want: true,
		},
		{
			name: "booth manual issue with lot",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 3, ReferenceType: "BOOTH", StockLotID: &lotID},
			want: true,
		},
		{
			name: "pos manual issue with lot",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 3, ReferenceType: "POS", StockLotID: &lotID},
			want: true,
		},
		{
			name: "shopee manual issue with lot",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 1, ReferenceType: "Shopee", StockLotID: &lotID},
			want: true,
		},
		{
			name: "booth POS sale must not be voidable here",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 1, ReferenceType: "BOOTH_SALE", StockLotID: &lotID},
			want: false,
		},
		{
			name: "daily stock out must not be voidable here",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 1, ReferenceType: "STOCK_OUT", StockLotID: &lotID},
			want: false,
		},
		{
			name: "order direct shipment must not be voidable here",
			m:    &domainStock.StockMovement{Type: domainStock.MovementOut, Quantity: 1, ReferenceType: "DIRECT", StockLotID: &lotID},
			want: false,
		},
		{
			name: "IN movement must not be voidable",
			m:    &domainStock.StockMovement{Type: domainStock.MovementIn, Quantity: 1, ReferenceType: "MANUAL"},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, usecasePurchasing.IsVoidableGoodsIssue(tc.m))
		})
	}
}

func TestVoidGoodsIssue_RestoresLotQuantityAndRecordsLotID(t *testing.T) {
	lotID := uint(55)
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{
			ID:            159,
			SKUID:         100,
			SKUCode:       "SKU-A",
			WarehouseID:   1,
			StockLotID:    &lotID,
			Type:          domainStock.MovementOut,
			Quantity:      3,
			ReferenceType: "BOOTH",
			ReferenceID:   "BOOTH-20261227-150154",
			Note:          "ออกบูธ",
		},
	}
	stockRepo := &fakeStockRepoP{
		stocks: map[uint]*domainStock.Stock{
			100: {SKUID: 100, WarehouseID: 1, Quantity: 7, AvailableQty: 7},
		},
		lots: map[uint]*domainStock.StockLot{
			lotID: {ID: lotID, SKUID: 100, WarehouseID: 1, Quantity: 7, AvailableQty: 7},
		},
	}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{}}, stockRepo, inlineTxMgrP{})

	rev, err := uc.VoidGoodsIssue(context.Background(), 159, "กรอกจำนวนผิด")
	require.NoError(t, err)
	require.NotNil(t, rev)
	require.NotNil(t, rev.StockLotID)
	assert.Equal(t, lotID, *rev.StockLotID)
	assert.Equal(t, 10, stockRepo.stocks[100].Quantity)
	assert.Equal(t, 10, stockRepo.stocks[100].AvailableQty)
	assert.Equal(t, 10, stockRepo.lots[lotID].Quantity)
	assert.Equal(t, 10, stockRepo.lots[lotID].AvailableQty)
}

func TestUpdateGoodsIssue_MetadataOnlyDoesNotTouchStock(t *testing.T) {
	lotID := uint(55)
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{
			ID:            70,
			SKUID:         100,
			SKUCode:       "SKU-A",
			WarehouseID:   1,
			StockLotID:    &lotID,
			Type:          domainStock.MovementOut,
			Quantity:      3,
			ReferenceType: "Manual",
			ReferenceID:   "OLD-REF",
			Note:          "old reason",
		},
	}
	stockRepo := &fakeStockRepoP{
		stocks: map[uint]*domainStock.Stock{
			100: {SKUID: 100, WarehouseID: 1, Quantity: 7, AvailableQty: 7},
		},
		lots: map[uint]*domainStock.StockLot{
			lotID: {ID: lotID, SKUID: 100, WarehouseID: 1, Quantity: 7, AvailableQty: 7},
		},
	}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{"SKU-A": {ID: 100, SKU: "SKU-A"}}},
		stockRepo, inlineTxMgrP{})

	updated, err := uc.UpdateGoodsIssue(context.Background(), 70, usecasePurchasing.UpdateGoodsIssueInput{
		SKU:      "sku-a",
		Qty:      3,
		Reason:   "แก้เหตุผลใหม่",
		Channel:  "Booth",
		OrderRef: "BOOTH-NEW",
	})
	require.NoError(t, err)
	assert.Equal(t, uint(70), updated.ID)
	assert.Equal(t, "Booth", updated.ReferenceType)
	assert.Equal(t, "BOOTH-NEW", updated.ReferenceID)
	assert.Equal(t, "แก้เหตุผลใหม่", updated.Note)
	// Stock and lot must remain untouched; no reversal movements created.
	assert.Equal(t, 7, stockRepo.stocks[100].Quantity)
	assert.Equal(t, 7, stockRepo.lots[lotID].Quantity)
	assert.Empty(t, stockRepo.movements)
}

func TestUpdateGoodsIssue_QuantityChangeUpdatesInPlaceWithoutExtraRows(t *testing.T) {
	lotID := uint(55)
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{
			ID:            71,
			SKUID:         100,
			SKUCode:       "SKU-A",
			WarehouseID:   1,
			StockLotID:    &lotID,
			Type:          domainStock.MovementOut,
			Quantity:      3,
			ReferenceType: "BOOTH",
			ReferenceID:   "BOOTH-01",
			Note:          "ออกบูธ",
		},
	}
	stockRepo := &fakeStockRepoP{
		stocks: map[uint]*domainStock.Stock{
			100: {SKUID: 100, WarehouseID: 1, Quantity: 7, AvailableQty: 7},
		},
		lots: map[uint]*domainStock.StockLot{
			lotID: {ID: lotID, SKUID: 100, WarehouseID: 1, Quantity: 7, AvailableQty: 7},
		},
	}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{"SKU-A": {ID: 100, SKU: "SKU-A"}}},
		stockRepo, inlineTxMgrP{})

	// Increase quantity from 3 to 5: restore 3 (7 -> 10), deduct 5 (10 -> 5), update row 71 in place.
	updated, err := uc.UpdateGoodsIssue(context.Background(), 71, usecasePurchasing.UpdateGoodsIssueInput{
		SKU:      "SKU-A",
		Qty:      5,
		Reason:   "แก้จำนวนจาก 3 เป็น 5",
		Channel:  "Booth",
		OrderRef: "BOOTH-01",
	})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, uint(71), updated.ID)
	assert.Equal(t, 5, updated.Quantity)
	assert.Equal(t, 5, stockRepo.stocks[100].Quantity)
	assert.Equal(t, 5, stockRepo.lots[lotID].Quantity)
	// No void or extra OUT movement rows created!
	assert.Empty(t, stockRepo.movements)
	assert.Len(t, repo.movements, 1)
	assert.Equal(t, 5, repo.movements[0].Quantity)

	// Decrease quantity from 5 to 2: restore 5 (5 -> 10), deduct 2 (10 -> 8), still row 71 in place.
	updated, err = uc.UpdateGoodsIssue(context.Background(), 71, usecasePurchasing.UpdateGoodsIssueInput{
		SKU:      "SKU-A",
		Qty:      2,
		Reason:   "ลดจำนวนเหลือ 2",
		Channel:  "Booth",
		OrderRef: "BOOTH-01",
	})
	require.NoError(t, err)
	assert.Equal(t, uint(71), updated.ID)
	assert.Equal(t, 2, updated.Quantity)
	assert.Equal(t, 8, stockRepo.stocks[100].Quantity)
	assert.Equal(t, 8, stockRepo.lots[lotID].Quantity)
	assert.Empty(t, stockRepo.movements)
	assert.Len(t, repo.movements, 1)
	assert.Equal(t, 2, repo.movements[0].Quantity)
}

func TestUpdateGoodsIssue_RejectsNonManualAndAlreadyVoided(t *testing.T) {
	repo := newWSRepo()
	repo.movements = []domainStock.StockMovement{
		{ID: 80, SKUID: 100, SKUCode: "SKU-A", WarehouseID: 1, Type: domainStock.MovementOut, Quantity: 1, ReferenceType: "BOOTH_SALE"},
		{ID: 81, SKUID: 100, SKUCode: "SKU-A", WarehouseID: 1, Type: domainStock.MovementOut, Quantity: 1, ReferenceType: "MANUAL_ISSUE"},
	}
	repo.voidedIDs[81] = true
	stockRepo := &fakeStockRepoP{stocks: map[uint]*domainStock.Stock{100: {SKUID: 100, WarehouseID: 1, Quantity: 10, AvailableQty: 10}}}
	uc := usecasePurchasing.NewPurchasingUsecaseWithTx(nil, repo,
		&fakeSKURepo{items: map[string]*domainSKU.SKU{"SKU-A": {ID: 100, SKU: "SKU-A"}}},
		stockRepo, inlineTxMgrP{})

	_, err := uc.UpdateGoodsIssue(context.Background(), 80, usecasePurchasing.UpdateGoodsIssueInput{SKU: "SKU-A", Qty: 2, Reason: "x"})
	var appErr *appErrors.AppError
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 400, appErr.StatusCode)

	_, err = uc.UpdateGoodsIssue(context.Background(), 81, usecasePurchasing.UpdateGoodsIssueInput{SKU: "SKU-A", Qty: 2, Reason: "x"})
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 409, appErr.StatusCode)

	// Invalid channel outside goods-issue whitelist must be rejected with 400.
	_, err = uc.UpdateGoodsIssue(context.Background(), 80, usecasePurchasing.UpdateGoodsIssueInput{SKU: "SKU-A", Qty: 2, Channel: "BOOTH_SALE"})
	require.True(t, errors.As(err, &appErr))
	assert.Equal(t, 400, appErr.StatusCode)
	assert.Equal(t, "INVALID_CHANNEL", appErr.Code)
}
