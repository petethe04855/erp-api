package purchasing

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	domainPurchasing "chawy-erp-api/internal/domain/purchasing"
	domainSeq "chawy-erp-api/internal/domain/sequence"
	domainSKU "chawy-erp-api/internal/domain/sku"
	domainStock "chawy-erp-api/internal/domain/stock"
	"chawy-erp-api/pkg/database"
	appErrors "chawy-erp-api/pkg/errors"

	"gorm.io/gorm"
)

// GoodsReceiveItemInput is one requested receive line. QtyReceived wins over
// Quantity when both are present, matching the legacy workspace payload.
type GoodsReceiveItemInput struct {
	SKU         string
	QtyReceived int
	Quantity    int
	UnitCost    *float64
	RetailPrice *float64
	ExpiryDate  string
	SupplierLot string
	QCStatus    string
}

// CreateGoodsReceiveInput mirrors the goods-receive screen payload.
type CreateGoodsReceiveInput struct {
	PORef       string
	ReceiveDate string
	Note        string
	Items       []GoodsReceiveItemInput
}

// CreateGoodsIssueInput mirrors the goods-issue screen payload.
type CreateGoodsIssueInput struct {
	SKU      string
	Qty      int
	Reason   string
	Channel  string
	OrderRef string
}

// UpdateGoodsIssueInput mirrors the goods-issue edit dialog payload.
type UpdateGoodsIssueInput struct {
	SKU      string
	Qty      int
	Reason   string
	Channel  string
	OrderRef string
}

type receiveItem struct {
	SKU         string
	Quantity    int
	UnitCost    float64
	RetailPrice float64
	SupplierLot string
	ExpiryDate  string
	QCStatus    string
}

// CreateGoodsReceive records a goods receipt (with or without a PO), creates
// stock lots and movements, and advances PO fulfillment. The whole workflow
// runs in one transaction so a partial failure leaves no trace.
func (u *purchasingUsecase) CreateGoodsReceive(ctx context.Context, in CreateGoodsReceiveInput) (*domainPurchasing.GoodsReceive, error) {
	receiveDate := in.ReceiveDate
	if receiveDate == "" {
		receiveDate = time.Now().Format("2006-01-02")
	}

	hasPO := strings.TrimSpace(in.PORef) != ""
	var po *domainPurchasing.PurchaseOrder
	if hasPO {
		existing, err := u.purchasingRepo.FindPOByRef(ctx, in.PORef)
		if err != nil {
			return nil, err
		}
		if existing == nil {
			return nil, appErrors.NewAppError("PO_NOT_FOUND", "Purchase order not found", 404)
		}
		if existing.Status == domainPurchasing.StatusReceived {
			return nil, appErrors.NewAppError("PO_ALREADY_RECEIVED",
				fmt.Sprintf("Purchase order %s has already been received in full", existing.PONo), 400)
		}
		if existing.Status == domainPurchasing.StatusCancelled {
			return nil, appErrors.NewAppError("PO_CANCELLED",
				fmt.Sprintf("Purchase order %s is cancelled", existing.PONo), 400)
		}
		po = existing
	}

	var itemsToReceive []receiveItem

	if len(in.Items) > 0 {
		for _, it := range in.Items {
			qty := it.QtyReceived
			if qty <= 0 && it.Quantity > 0 {
				qty = it.Quantity
			}
			if it.SKU == "" || qty <= 0 {
				continue
			}

			qc := it.QCStatus
			if qc == "" {
				qc = "Accepted"
			}
			expiry := strings.TrimSpace(it.ExpiryDate)
			if expiry == "" {
				if parsedDate, err := time.Parse("2006-01-02", receiveDate); err == nil {
					expiry = parsedDate.AddDate(1, 6, 0).Format("2006-01-02")
				} else {
					expiry = time.Now().AddDate(1, 6, 0).Format("2006-01-02")
				}
			}

			unitCost := 0.0
			if it.UnitCost != nil {
				unitCost = *it.UnitCost
			} else if hasPO {
				// Fallback to PO unit cost if not explicitly passed.
				for _, poi := range po.Items {
					if strings.EqualFold(poi.SKU, it.SKU) && poi.UnitCost > 0 {
						unitCost = poi.UnitCost
						break
					}
				}
			}

			if unitCost <= 0 {
				return nil, appErrors.NewAppError("UNIT_COST_REQUIRED",
					fmt.Sprintf("กรุณาระบุราคาต้นทุนต่อหน่วยที่มากกว่า 0 สำหรับ SKU %s", it.SKU), 400)
			}

			retailPrice := 0.0
			if it.RetailPrice != nil {
				retailPrice = *it.RetailPrice
			}

			itemsToReceive = append(itemsToReceive, receiveItem{
				SKU:         strings.ToUpper(strings.TrimSpace(it.SKU)),
				Quantity:    qty,
				UnitCost:    unitCost,
				RetailPrice: retailPrice,
				SupplierLot: it.SupplierLot,
				ExpiryDate:  expiry,
				QCStatus:    qc,
			})
		}
	} else if hasPO {
		defaultExpiry := time.Now().AddDate(1, 6, 0).Format("2006-01-02")
		if parsedDate, err := time.Parse("2006-01-02", receiveDate); err == nil {
			defaultExpiry = parsedDate.AddDate(1, 6, 0).Format("2006-01-02")
		}
		for _, it := range po.Items {
			remaining := it.Quantity - it.ReceivedQty
			if remaining > 0 {
				itemsToReceive = append(itemsToReceive, receiveItem{
					SKU:         strings.ToUpper(strings.TrimSpace(it.SKU)),
					Quantity:    remaining,
					UnitCost:    it.UnitCost,
					RetailPrice: 0,
					ExpiryDate:  defaultExpiry,
					QCStatus:    "Accepted",
				})
			}
		}
	}

	if len(itemsToReceive) == 0 {
		return nil, appErrors.NewAppError("NOTHING_TO_RECEIVE", "No remaining items to receive", 400)
	}

	var createdGR *domainPurchasing.GoodsReceive

	run := func(txCtx context.Context) error {
		var poIDPtr *uint
		supplierName := ""

		if hasPO {
			// Lock the PO row to prevent concurrent double receive.
			lockedPO, err := u.purchasingRepo.FindPOByIDForUpdate(txCtx, po.ID)
			if err != nil {
				return err
			}
			if lockedPO == nil {
				return errors.New("purchase order not found")
			}
			if lockedPO.Status == domainPurchasing.StatusReceived {
				return errors.New("Purchase order has already been received")
			}
			if lockedPO.Status == domainPurchasing.StatusCancelled {
				return errors.New("Purchase order has been cancelled")
			}

			poIDPtr = &lockedPO.ID
			supplierName = lockedPO.SupplierName

			// FULL-14: map PO lines to a slice so duplicate SKUs on separate
			// lines are honored instead of collapsing to the last line.
			poLineIndex := make(map[string][]*domainPurchasing.POItem)
			for i := range lockedPO.Items {
				skuKey := strings.ToUpper(strings.TrimSpace(lockedPO.Items[i].SKU))
				poLineIndex[skuKey] = append(poLineIndex[skuKey], &lockedPO.Items[i])
			}

			// FULL-10: QC-rejected units are validated against the PO but do
			// not count as received for fulfillment purposes.
			receivedAgg := make(map[string]int)
			for _, recIt := range itemsToReceive {
				lines, exists := poLineIndex[recIt.SKU]
				if !exists || len(lines) == 0 {
					return fmt.Errorf("SKU %s does not belong to purchase order %s", recIt.SKU, lockedPO.PONo)
				}
				remaining := 0
				for _, poIt := range lines {
					remaining += poIt.Quantity - poIt.ReceivedQty
				}
				receivedAgg[recIt.SKU] += recIt.Quantity
				if receivedAgg[recIt.SKU] > remaining {
					return fmt.Errorf("quantity to receive for SKU %s (%d) exceeds remaining PO quantity (%d)", recIt.SKU, receivedAgg[recIt.SKU], remaining)
				}
			}

			receivedAccepted := make(map[string]int)
			for _, recIt := range itemsToReceive {
				qcUpper := strings.ToUpper(strings.TrimSpace(recIt.QCStatus))
				if qcUpper == "" || qcUpper == "ACCEPTED" || qcUpper == "PASS" || qcUpper == "PASSED" {
					receivedAccepted[recIt.SKU] += recIt.Quantity
				}
			}

			// FULL-14: distribute accepted quantities across duplicate PO lines
			// in order, filling each line's remaining amount first.
			for skuKey, qtyAdded := range receivedAccepted {
				left := qtyAdded
				for _, poIt := range poLineIndex[skuKey] {
					if left <= 0 {
						break
					}
					lineRemaining := poIt.Quantity - poIt.ReceivedQty
					if lineRemaining <= 0 {
						continue
					}
					take := lineRemaining
					if left < take {
						take = left
					}
					poIt.ReceivedQty += take
					left -= take
					if err := u.purchasingRepo.UpdatePOItemReceivedQty(txCtx, poIt.ID, poIt.ReceivedQty); err != nil {
						return err
					}
				}
			}

			allDone := true
			for i := range lockedPO.Items {
				if lockedPO.Items[i].ReceivedQty < lockedPO.Items[i].Quantity {
					allDone = false
					break
				}
			}

			if allDone {
				lockedPO.Status = domainPurchasing.StatusReceived
			}
			lockedPO.UpdatedAt = time.Now()
			if in.Note != "" {
				lockedPO.Note = in.Note
			}
			if err := u.purchasingRepo.UpdatePO(txCtx, lockedPO); err != nil {
				return err
			}
			po = lockedPO
		}

		grCode := fmt.Sprintf("GR-%s-%04d", time.Now().Format("2006/01/02"), time.Now().UnixNano()%10000)
		if u.seqUsecase != nil {
			var docDate *time.Time
			if parsed, err := time.Parse("2006-01-02", receiveDate); err == nil {
				docDate = &parsed
			}
			if genCode, err := u.seqUsecase.Generate(txCtx, string(domainSeq.TypeGoodsReceive), docDate); err == nil && genCode != "" {
				grCode = genCode
			}
		}

		gr := &domainPurchasing.GoodsReceive{
			Code:         grCode,
			POID:         poIDPtr,
			PORef:        in.PORef,
			SupplierName: supplierName,
			ReceiveDate:  receiveDate,
			Note:         in.Note,
			CreatedAt:    time.Now(),
			UpdatedAt:    time.Now(),
		}

		// Resolve every SKU and stage the GR lines first: the repository writes
		// header + lines together and we need the line IDs for lot numbering.
		grItems := make([]domainPurchasing.GoodsReceiveItem, 0, len(itemsToReceive))
		skus := make([]*domainSKU.SKU, len(itemsToReceive))
		for i, it := range itemsToReceive {
			s, err := u.findSKUByCode(txCtx, it.SKU)
			if err != nil {
				return err
			}
			if s == nil {
				return fmt.Errorf("SKU %s not found in system", it.SKU)
			}
			skus[i] = s
			grItems = append(grItems, domainPurchasing.GoodsReceiveItem{
				SKU:         s.SKU,
				Name:        s.Name,
				Quantity:    it.Quantity,
				UnitCost:    it.UnitCost,
				RetailPrice: it.RetailPrice,
				SupplierLot: it.SupplierLot,
				ExpiryDate:  it.ExpiryDate,
				QCStatus:    it.QCStatus,
				CreatedAt:   time.Now(),
			})
		}

		if err := u.purchasingRepo.CreateGoodsReceiveDoc(txCtx, gr, grItems); err != nil {
			return err
		}
		createdGR = gr

		for i, it := range itemsToReceive {
			s := skus[i]

			// FULL-10: only QC-accepted units become sellable stock. Rejected
			// units stay on the GR for traceability.
			qcUpper := strings.ToUpper(strings.TrimSpace(it.QCStatus))
			qcAccepted := qcUpper == "" || qcUpper == "ACCEPTED" || qcUpper == "PASS" || qcUpper == "PASSED"

			stk, err := u.stockRepo.GetBySKUIDForUpdate(txCtx, s.ID, 1)
			if err != nil {
				return err
			}
			beforeQty := 0
			if stk != nil {
				beforeQty = stk.Quantity
			}
			afterQty := beforeQty
			if qcAccepted {
				updatedStk, err := u.stockRepo.UpdateQuantity(txCtx, s.ID, 1, it.Quantity)
				if err != nil {
					return err
				}
				afterQty = updatedStk.Quantity
			}

			var stockLotID *uint
			if qcAccepted {
				lotNumber := it.SupplierLot
				if lotNumber == "" {
					lotNumber = fmt.Sprintf("LOT-%s-%d", time.Now().Format("20060102"), grItems[i].ID)
				}

				stockLot := &domainStock.StockLot{
					SKUID:        s.ID,
					SKUCode:      s.SKU,
					WarehouseID:  1,
					LotNumber:    lotNumber,
					SupplierLot:  it.SupplierLot,
					ExpiryDate:   it.ExpiryDate,
					Quantity:     it.Quantity,
					AvailableQty: it.Quantity,
					UnitCost:     it.UnitCost,
					RetailPrice:  it.RetailPrice,
					ReceivedAt:   time.Now(),
					CreatedAt:    time.Now(),
					UpdatedAt:    time.Now(),
				}
				if err := u.stockRepo.CreateLot(txCtx, stockLot); err != nil {
					return err
				}
				stockLotID = &stockLot.ID

				// Update SKU master with latest unit cost and selling price.
				if it.UnitCost > 0 {
					s.CostPrice = it.UnitCost
				}
				if it.RetailPrice > 0 {
					s.Price = it.RetailPrice
				}
				s.UpdatedAt = time.Now()
				if err := u.skuRepo.Update(txCtx, s); err != nil {
					return err
				}
			}

			note := in.Note
			if it.SupplierLot != "" || it.ExpiryDate != "" {
				note = fmt.Sprintf("%s [Lot: %s, Exp: %s]", note, it.SupplierLot, it.ExpiryDate)
			}
			if it.UnitCost > 0 || it.RetailPrice > 0 {
				note = fmt.Sprintf("%s [Cost: %.2f, Price: %.2f]", note, it.UnitCost, it.RetailPrice)
			}
			if !qcAccepted {
				if note != "" {
					note += " "
				}
				note += fmt.Sprintf("[QC %s — not added to sellable stock]", it.QCStatus)
			}

			// Rejected units still generate a movement trail, but as a
			// QC_REJECT type with zero stock effect.
			movementType := domainStock.MovementIn
			movementQty := it.Quantity
			if !qcAccepted {
				movementType = domainStock.MovementType("QC_REJECT")
				movementQty = 0
			}

			movement := &domainStock.StockMovement{
				SKUID:         s.ID,
				SKUCode:       s.SKU,
				WarehouseID:   1,
				StockLotID:    stockLotID,
				Type:          movementType,
				Quantity:      movementQty,
				BeforeQty:     beforeQty,
				AfterQty:      afterQty,
				ReferenceType: "GOODS_RECEIVE",
				ReferenceID:   gr.Code,
				Note:          strings.TrimSpace(note),
				CreatedAt:     time.Now(),
			}
			if err := u.stockRepo.CreateMovement(txCtx, movement); err != nil {
				return err
			}
		}

		return nil
	}

	if err := u.withTx(ctx, run); err != nil {
		return nil, err
	}

	return createdGR, nil
}

// CreateGoodsIssue deducts stock for a manual issue and records the movement.
func (u *purchasingUsecase) CreateGoodsIssue(ctx context.Context, in CreateGoodsIssueInput) (*domainStock.StockMovement, error) {
	if in.Qty <= 0 {
		return nil, appErrors.NewAppError("INVALID_QUANTITY", "Quantity must be greater than 0", 400)
	}

	skuCode := strings.ToUpper(strings.TrimSpace(in.SKU))
	s, err := u.findSKUByCode(ctx, skuCode)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, appErrors.NewAppError("SKU_NOT_FOUND", "SKU not found", 404)
	}

	var lastMovement *domainStock.StockMovement
	run := func(txCtx context.Context) error {
		m, err := u.issueGoodsInTx(txCtx, s, 1, in)
		if err != nil {
			return err
		}
		lastMovement = m
		return nil
	}

	if err := u.withTx(ctx, run); err != nil {
		return nil, err
	}

	return lastMovement, nil
}

func normalizeGoodsIssueChannel(channel string) string {
	refType := strings.TrimSpace(channel)
	if refType == "" {
		return "MANUAL_ISSUE"
	}
	return refType
}

func isAllowedGoodsIssueChannel(refType string) bool {
	switch strings.ToUpper(strings.TrimSpace(refType)) {
	case "", "MANUAL_ISSUE", "MANUAL", "SHOPEE", "TIKTOK", "BOOTH", "POS":
		return true
	default:
		return false
	}
}

func (u *purchasingUsecase) issueGoodsInTx(txCtx context.Context, s *domainSKU.SKU, whID uint, in CreateGoodsIssueInput) (*domainStock.StockMovement, error) {
	if whID == 0 {
		whID = 1
	}
	refType := normalizeGoodsIssueChannel(in.Channel)

	stk, err := u.stockRepo.GetBySKUIDForUpdate(txCtx, s.ID, whID)
	if err != nil {
		return nil, err
	}
	if stk == nil {
		return nil, errors.New("Stock not found for SKU")
	}
	if stk.Quantity < in.Qty {
		return nil, fmt.Errorf("insufficient total stock: current %d, required %d", stk.Quantity, in.Qty)
	}
	if stk.AvailableQty < in.Qty {
		return nil, fmt.Errorf("insufficient available stock (allocated for reservations): available %d, required %d", stk.AvailableQty, in.Qty)
	}

	lots, err := u.stockRepo.GetAvailableLotsForUpdate(txCtx, s.ID, whID)
	if err != nil {
		return nil, err
	}

	beforeQty := stk.Quantity
	updatedStk, err := u.stockRepo.UpdateQuantity(txCtx, s.ID, whID, -in.Qty)
	if err != nil {
		return nil, err
	}

	var lastMovement *domainStock.StockMovement
	needed := in.Qty
	currentStockQty := beforeQty
	for _, lot := range lots {
		if needed <= 0 {
			break
		}
		lotAvail := lot.Quantity - lot.ReservedQty
		if lotAvail <= 0 {
			continue
		}
		deductQty := lotAvail
		if deductQty > needed {
			deductQty = needed
		}
		if _, err := u.stockRepo.DeductLotQuantity(txCtx, lot.ID, deductQty); err != nil {
			return nil, err
		}
		m := &domainStock.StockMovement{
			SKUID:         s.ID,
			SKUCode:       s.SKU,
			WarehouseID:   whID,
			StockLotID:    &lot.ID,
			Type:          domainStock.MovementOut,
			Quantity:      deductQty,
			BeforeQty:     currentStockQty,
			AfterQty:      currentStockQty - deductQty,
			ReferenceType: refType,
			ReferenceID:   in.OrderRef,
			Note:          in.Reason,
			CreatedAt:     time.Now(),
		}
		if err := u.stockRepo.CreateMovement(txCtx, m); err != nil {
			return nil, err
		}
		lastMovement = m
		currentStockQty -= deductQty
		needed -= deductQty
	}

	if needed > 0 {
		m := &domainStock.StockMovement{
			SKUID:         s.ID,
			SKUCode:       s.SKU,
			WarehouseID:   whID,
			Type:          domainStock.MovementOut,
			Quantity:      needed,
			BeforeQty:     currentStockQty,
			AfterQty:      updatedStk.Quantity,
			ReferenceType: refType,
			ReferenceID:   in.OrderRef,
			Note:          in.Reason,
			CreatedAt:     time.Now(),
		}
		if err := u.stockRepo.CreateMovement(txCtx, m); err != nil {
			return nil, err
		}
		lastMovement = m
	}

	return lastMovement, nil
}

// IsVoidableGoodsIssue reports whether an OUT stock movement was created as a
// manual goods issue and can safely be voided or edited from the Goods Issue screen.
// Movements created by Sales Orders, Booth POS, Daily Stock-Out, or CRM
// must be reversed from their own origin module.
func IsVoidableGoodsIssue(m *domainStock.StockMovement) bool {
	if m == nil || m.Type != domainStock.MovementOut || m.Quantity <= 0 {
		return false
	}
	return isAllowedGoodsIssueChannel(m.ReferenceType)
}

func (u *purchasingUsecase) voidGoodsIssueInTx(txCtx context.Context, m *domainStock.StockMovement, prefix, reason string) (*domainStock.StockMovement, error) {
	whID := m.WarehouseID
	if whID == 0 {
		whID = 1
	}

	stk, err := u.stockRepo.GetBySKUIDForUpdate(txCtx, m.SKUID, whID)
	if err != nil {
		return nil, err
	}
	if stk == nil {
		return nil, appErrors.NewAppError("STOCK_NOT_FOUND", "ไม่พบข้อมูลสต็อกของสินค้านี้", 404)
	}

	beforeQty := stk.Quantity
	updatedStk, err := u.stockRepo.UpdateQuantity(txCtx, m.SKUID, whID, m.Quantity)
	if err != nil {
		return nil, err
	}
	if m.StockLotID != nil {
		if _, err := u.stockRepo.DeductLotQuantity(txCtx, *m.StockLotID, -m.Quantity); err != nil {
			return nil, err
		}
	}

	note := fmt.Sprintf("%s GI-%04d", prefix, m.ID)
	if trimmed := strings.TrimSpace(reason); trimmed != "" {
		note = fmt.Sprintf("%s: %s", note, trimmed)
	}
	if len([]rune(note)) > 250 {
		note = string([]rune(note)[:250])
	}

	reversal := &domainStock.StockMovement{
		SKUID:         m.SKUID,
		SKUCode:       m.SKUCode,
		WarehouseID:   whID,
		StockLotID:    m.StockLotID,
		Type:          domainStock.MovementIn,
		Quantity:      m.Quantity,
		BeforeQty:     beforeQty,
		AfterQty:      updatedStk.Quantity,
		ReferenceType: domainPurchasing.GoodsIssueVoidRefType,
		ReferenceID:   strconv.FormatUint(uint64(m.ID), 10),
		Note:          note,
		CreatedAt:     time.Now(),
	}
	if err := u.stockRepo.CreateMovement(txCtx, reversal); err != nil {
		return nil, err
	}
	return reversal, nil
}

// VoidGoodsIssue reverses a manual goods issue by restoring stock (and lot quantity
// if lot-allocated) and appending an IN reversal movement in a single transaction,
// preserving the stock ledger.
func (u *purchasingUsecase) VoidGoodsIssue(ctx context.Context, id uint, reason string) (*domainStock.StockMovement, error) {
	var reversal *domainStock.StockMovement

	run := func(txCtx context.Context) error {
		m, err := u.purchasingRepo.FindGoodsIssueByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if m == nil {
			return appErrors.NewAppError("GOODS_ISSUE_NOT_FOUND", "ไม่พบใบเบิกสินค้าที่ต้องการยกเลิก", 404)
		}
		if !IsVoidableGoodsIssue(m) {
			return appErrors.NewAppError("GOODS_ISSUE_NOT_VOIDABLE", "รายการนี้ไม่ได้มาจากการเบิกสินค้าด้วยมือ ไม่สามารถยกเลิกจากหน้านี้ได้", 400)
		}

		voidedMap, err := u.purchasingRepo.FindVoidedGoodsIssueIDs(txCtx, []uint{m.ID})
		if err != nil {
			return err
		}
		if voidedMap[m.ID] {
			return appErrors.NewAppError("GOODS_ISSUE_ALREADY_VOIDED", "ใบเบิกสินค้านี้ถูกยกเลิกไปแล้ว", 409)
		}

		rev, err := u.voidGoodsIssueInTx(txCtx, m, "ยกเลิกใบเบิก", reason)
		if err != nil {
			return err
		}
		reversal = rev
		return nil
	}

	if err := u.withTx(ctx, run); err != nil {
		return nil, err
	}

	return reversal, nil
}

// UpdateGoodsIssue updates a manual goods issue in place without creating
// extra void/re-issue rows. Metadata-only edits update text fields directly;
// SKU or quantity changes restore the old stock/lot, deduct the new stock/lot,
// and update the existing stock_movements row inside a single transaction.
func (u *purchasingUsecase) UpdateGoodsIssue(ctx context.Context, id uint, in UpdateGoodsIssueInput) (*domainStock.StockMovement, error) {
	if in.Qty <= 0 {
		return nil, appErrors.NewAppError("INVALID_QUANTITY", "Quantity must be greater than 0", 400)
	}
	skuCode := strings.ToUpper(strings.TrimSpace(in.SKU))
	if skuCode == "" {
		return nil, appErrors.NewAppError("INVALID_SKU", "SKU is required", 400)
	}
	refType := normalizeGoodsIssueChannel(in.Channel)
	if !isAllowedGoodsIssueChannel(refType) {
		return nil, appErrors.NewAppError("INVALID_CHANNEL", "ช่องทางการเบิกสินค้าไม่ถูกต้อง", 400)
	}

	var result *domainStock.StockMovement

	run := func(txCtx context.Context) error {
		m, err := u.purchasingRepo.FindGoodsIssueByIDForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if m == nil {
			return appErrors.NewAppError("GOODS_ISSUE_NOT_FOUND", "ไม่พบใบเบิกสินค้าที่ต้องการแก้ไข", 404)
		}
		if !IsVoidableGoodsIssue(m) {
			return appErrors.NewAppError("GOODS_ISSUE_NOT_VOIDABLE", "รายการนี้ไม่ได้มาจากการเบิกสินค้าด้วยมือ ไม่สามารถแก้ไขจากหน้านี้ได้", 400)
		}

		voidedMap, err := u.purchasingRepo.FindVoidedGoodsIssueIDs(txCtx, []uint{m.ID})
		if err != nil {
			return err
		}
		if voidedMap[m.ID] {
			return appErrors.NewAppError("GOODS_ISSUE_ALREADY_VOIDED", "ใบเบิกสินค้านี้ถูกยกเลิกไปแล้ว ไม่สามารถแก้ไขได้", 409)
		}

		sameSKU := strings.EqualFold(strings.TrimSpace(m.SKUCode), skuCode)
		if sameSKU && m.Quantity == in.Qty {
			if err := u.purchasingRepo.UpdateGoodsIssueMetadata(txCtx, m.ID, refType, in.OrderRef, in.Reason); err != nil {
				return err
			}
			updated := *m
			updated.ReferenceType = refType
			updated.ReferenceID = in.OrderRef
			updated.Note = in.Reason
			result = &updated
			return nil
		}

		whID := m.WarehouseID
		if whID == 0 {
			whID = 1
		}

		// 1. Restore old stock & lot inside the same transaction (no reversal row created).
		oldStk, err := u.stockRepo.GetBySKUIDForUpdate(txCtx, m.SKUID, whID)
		if err != nil {
			return err
		}
		if oldStk == nil {
			return appErrors.NewAppError("STOCK_NOT_FOUND", "ไม่พบข้อมูลสต็อกของสินค้าเดิม", 404)
		}
		if _, err := u.stockRepo.UpdateQuantity(txCtx, m.SKUID, whID, m.Quantity); err != nil {
			return err
		}
		if m.StockLotID != nil {
			if _, err := u.stockRepo.DeductLotQuantity(txCtx, *m.StockLotID, -m.Quantity); err != nil {
				return err
			}
		}

		// 2. Resolve target SKU & validate available stock.
		s, err := u.findSKUByCode(txCtx, skuCode)
		if err != nil {
			return err
		}
		if s == nil {
			return appErrors.NewAppError("SKU_NOT_FOUND", "SKU not found", 404)
		}

		stk, err := u.stockRepo.GetBySKUIDForUpdate(txCtx, s.ID, whID)
		if err != nil {
			return err
		}
		if stk == nil {
			return appErrors.NewAppError("STOCK_NOT_FOUND", "ไม่พบข้อมูลสต็อกของสินค้านี้", 404)
		}
		if stk.Quantity < in.Qty {
			return fmt.Errorf("insufficient total stock: current %d, required %d", stk.Quantity, in.Qty)
		}
		if stk.AvailableQty < in.Qty {
			return fmt.Errorf("insufficient available stock (allocated for reservations): available %d, required %d", stk.AvailableQty, in.Qty)
		}

		lots, err := u.stockRepo.GetAvailableLotsForUpdate(txCtx, s.ID, whID)
		if err != nil {
			return err
		}

		beforeQty := stk.Quantity
		updatedStk, err := u.stockRepo.UpdateQuantity(txCtx, s.ID, whID, -in.Qty)
		if err != nil {
			return err
		}

		// 3. Deduct from lot(s) and update the existing movement row in place.
		needed := in.Qty
		currentStockQty := beforeQty
		updatedFirst := false
		var primaryUpdated domainStock.StockMovement

		for _, lot := range lots {
			if needed <= 0 {
				break
			}
			lotAvail := lot.Quantity - lot.ReservedQty
			if lotAvail <= 0 {
				continue
			}
			deductQty := lotAvail
			if deductQty > needed {
				deductQty = needed
			}
			if _, err := u.stockRepo.DeductLotQuantity(txCtx, lot.ID, deductQty); err != nil {
				return err
			}
			lotID := lot.ID
			if !updatedFirst {
				primaryUpdated = *m
				primaryUpdated.SKUID = s.ID
				primaryUpdated.SKUCode = s.SKU
				primaryUpdated.StockLotID = &lotID
				primaryUpdated.Quantity = deductQty
				primaryUpdated.BeforeQty = currentStockQty
				primaryUpdated.AfterQty = currentStockQty - deductQty
				primaryUpdated.ReferenceType = refType
				primaryUpdated.ReferenceID = in.OrderRef
				primaryUpdated.Note = in.Reason
				if err := u.purchasingRepo.UpdateGoodsIssue(txCtx, &primaryUpdated); err != nil {
					return err
				}
				updatedFirst = true
			} else {
				overflow := &domainStock.StockMovement{
					SKUID:         s.ID,
					SKUCode:       s.SKU,
					WarehouseID:   whID,
					StockLotID:    &lotID,
					Type:          domainStock.MovementOut,
					Quantity:      deductQty,
					BeforeQty:     currentStockQty,
					AfterQty:      currentStockQty - deductQty,
					ReferenceType: refType,
					ReferenceID:   in.OrderRef,
					Note:          in.Reason,
					CreatedAt:     m.CreatedAt,
				}
				if err := u.stockRepo.CreateMovement(txCtx, overflow); err != nil {
					return err
				}
			}
			currentStockQty -= deductQty
			needed -= deductQty
		}

		if needed > 0 {
			if !updatedFirst {
				primaryUpdated = *m
				primaryUpdated.SKUID = s.ID
				primaryUpdated.SKUCode = s.SKU
				primaryUpdated.StockLotID = nil
				primaryUpdated.Quantity = needed
				primaryUpdated.BeforeQty = currentStockQty
				primaryUpdated.AfterQty = updatedStk.Quantity
				primaryUpdated.ReferenceType = refType
				primaryUpdated.ReferenceID = in.OrderRef
				primaryUpdated.Note = in.Reason
				if err := u.purchasingRepo.UpdateGoodsIssue(txCtx, &primaryUpdated); err != nil {
					return err
				}
			} else {
				overflow := &domainStock.StockMovement{
					SKUID:         s.ID,
					SKUCode:       s.SKU,
					WarehouseID:   whID,
					Type:          domainStock.MovementOut,
					Quantity:      needed,
					BeforeQty:     currentStockQty,
					AfterQty:      updatedStk.Quantity,
					ReferenceType: refType,
					ReferenceID:   in.OrderRef,
					Note:          in.Reason,
					CreatedAt:     m.CreatedAt,
				}
				if err := u.stockRepo.CreateMovement(txCtx, overflow); err != nil {
					return err
				}
			}
		}

		result = &primaryUpdated
		return nil
	}

	if err := u.withTx(ctx, run); err != nil {
		return nil, err
	}

	return result, nil
}

// findSKUByCode resolves a SKU code case-insensitively (and ignoring
// surrounding spaces), matching the UPPER(TRIM(sku)) lookup the workspace
// screens used before the logic moved into this usecase.
func (u *purchasingUsecase) findSKUByCode(ctx context.Context, code string) (*domainSKU.SKU, error) {
	s, err := u.skuRepo.FindBySKU(ctx, code)
	if err != nil || s != nil {
		return s, err
	}
	// Fall back to a search so rows stored with different casing still match.
	items, _, err := u.skuRepo.FindAll(ctx, domainSKU.Query{Search: code, Page: 1, Limit: 20})
	if err != nil {
		return nil, err
	}
	want := strings.ToUpper(strings.TrimSpace(code))
	for i := range items {
		if strings.ToUpper(strings.TrimSpace(items[i].SKU)) == want {
			return &items[i], nil
		}
	}
	return nil, nil
}

// withTx runs fn inside the configured transaction manager. It falls back to a
// direct GORM transaction when no manager was injected (tests, legacy wiring).
func (u *purchasingUsecase) withTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	if u.txMgr != nil {
		return u.txMgr.Transaction(ctx, fn)
	}
	if u.db == nil {
		return fn(ctx)
	}
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(database.WithTxContext(ctx, tx))
	})
}
