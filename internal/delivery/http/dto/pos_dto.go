package dto

import (
	"time"

	domainPOS "chawy-erp-api/internal/domain/pos"
)

// PosCartLine is one SKU quantity in a booth cart.
type PosCartLine struct {
	SKUID uint `json:"skuId"`
	Qty   int  `json:"qty"`
}

// PosQuoteRequest prices a cart without saving it.
type PosQuoteRequest struct {
	Lines []PosCartLine `json:"lines"`
}

// PosSaleRequest records a bill and takes its stock out of the inventory.
type PosSaleRequest struct {
	ClientRef     string          `json:"clientRef"`
	Lines         []PosCartLine `json:"lines"`
	PaymentMethod string          `json:"paymentMethod"`
	CashReceived  *float64        `json:"cashReceived"`
	ExpectedTotal *float64        `json:"expectedTotal"`
}

// PosVoidRequest voids a bill.
type PosVoidRequest struct {
	Reason string `json:"reason"`
}

// PosFlavorDTO is a treat button priced by the set prices.
type PosFlavorDTO struct {
	SKUID uint   `json:"skuId"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// PosSetDTO is one set price.
type PosSetDTO struct {
	Size  int     `json:"size"`
	Price float64 `json:"price"`
}

// PosItemDTO is a per-piece button.
type PosItemDTO struct {
	SKUID uint    `json:"skuId"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
}

// PosDiscountDTO is the minimum-spend discount.
type PosDiscountDTO struct {
	Enabled bool    `json:"enabled"`
	Min     float64 `json:"min"`
	Type    string  `json:"type"`
	Value   float64 `json:"value"`
}

// PosConfigDTO is the booth config, in requests and responses.
type PosConfigDTO struct {
	WarehouseID uint             `json:"warehouseId"`
	Flavors     []PosFlavorDTO `json:"flavors"`
	Sets        []PosSetDTO    `json:"sets"`
	Items       []PosItemDTO   `json:"items"`
	Discount    PosDiscountDTO `json:"discount"`
}

// ToDomain converts the request config.
func (c PosConfigDTO) ToDomain() domainPOS.Config {
	out := domainPOS.Config{
		WarehouseID: c.WarehouseID,
		Flavors:     []domainPOS.Flavor{}, Sets: []domainPOS.SetPrice{}, Items: []domainPOS.Item{},
		Discount: domainPOS.Discount{Enabled: c.Discount.Enabled, Min: c.Discount.Min, Type: c.Discount.Type, Value: c.Discount.Value},
	}
	for _, f := range c.Flavors {
		out.Flavors = append(out.Flavors, domainPOS.Flavor{SKUID: f.SKUID, Name: f.Name, Color: f.Color})
	}
	for _, s := range c.Sets {
		out.Sets = append(out.Sets, domainPOS.SetPrice{Size: s.Size, Price: s.Price})
	}
	for _, it := range c.Items {
		out.Items = append(out.Items, domainPOS.Item{SKUID: it.SKUID, Name: it.Name, Price: it.Price})
	}
	return out
}

// PosConfigFromDomain converts a stored config.
func PosConfigFromDomain(c domainPOS.Config) PosConfigDTO {
	out := PosConfigDTO{
		WarehouseID: c.WarehouseID,
		Flavors:     []PosFlavorDTO{}, Sets: []PosSetDTO{}, Items: []PosItemDTO{},
		Discount: PosDiscountDTO{Enabled: c.Discount.Enabled, Min: c.Discount.Min, Type: c.Discount.Type, Value: c.Discount.Value},
	}
	for _, f := range c.Flavors {
		out.Flavors = append(out.Flavors, PosFlavorDTO{SKUID: f.SKUID, Name: f.Name, Color: f.Color})
	}
	for _, s := range c.Sets {
		out.Sets = append(out.Sets, PosSetDTO{Size: s.Size, Price: s.Price})
	}
	for _, it := range c.Items {
		out.Items = append(out.Items, PosItemDTO{SKUID: it.SKUID, Name: it.Name, Price: it.Price})
	}
	return out
}

// PosLotDTO is how much of a line came out of one lot.
type PosLotDTO struct {
	LotID     uint   `json:"lotId"`
	LotNumber string `json:"lotNumber"`
	Qty       int    `json:"qty"`
}

// PosSaleLineDTO is one line of a bill.
type PosSaleLineDTO struct {
	SKUID     uint          `json:"skuId"`
	SKUCode   string        `json:"skuCode"`
	Name      string        `json:"name"`
	Kind      string        `json:"kind"`
	Qty       int           `json:"qty"`
	UnitPrice float64       `json:"unitPrice"`
	Amount    float64       `json:"amount"`
	Lots      []PosLotDTO `json:"lots"`
}

// PosTreatPartDTO is one set size used on a bill.
type PosTreatPartDTO struct {
	Size      int     `json:"size"`
	Count     int     `json:"count"`
	UnitPrice float64 `json:"unitPrice"`
}

// PosSaleDTO is a bill.
type PosSaleDTO struct {
	ID            uint                `json:"id"`
	SaleNo        string              `json:"saleNo"`
	ClientRef     string              `json:"clientRef"`
	WarehouseID   uint                `json:"warehouseId"`
	SellerID      uint                `json:"sellerId"`
	SellerName    string              `json:"sellerName"`
	Lines         []PosSaleLineDTO  `json:"lines"`
	Bags          int                 `json:"bags"`
	TreatLabel    string              `json:"treatLabel"`
	TreatParts    []PosTreatPartDTO `json:"treatParts"`
	TreatTotal    float64             `json:"treatTotal"`
	ItemsTotal    float64             `json:"itemsTotal"`
	Subtotal      float64             `json:"subtotal"`
	Discount      float64             `json:"discount"`
	Total         float64             `json:"total"`
	PaymentMethod string              `json:"paymentMethod"`
	CashReceived  float64             `json:"cashReceived"`
	Change        float64             `json:"change"`
	Status        string              `json:"status"`
	VoidedAt      *time.Time          `json:"voidedAt"`
	VoidedBy      string              `json:"voidedBy"`
	VoidReason    string              `json:"voidReason"`
	CreatedAt     time.Time           `json:"createdAt"`
}

func posLines(lines []domainPOS.SaleLine) []PosSaleLineDTO {
	out := make([]PosSaleLineDTO, 0, len(lines))
	for _, l := range lines {
		lots := make([]PosLotDTO, 0, len(l.Lots))
		for _, a := range l.Lots {
			lots = append(lots, PosLotDTO{LotID: a.LotID, LotNumber: a.LotNumber, Qty: a.Qty})
		}
		out = append(out, PosSaleLineDTO{SKUID: l.SKUID, SKUCode: l.SKUCode, Name: l.Name, Kind: l.Kind,
			Qty: l.Qty, UnitPrice: l.UnitPrice, Amount: l.Amount, Lots: lots})
	}
	return out
}

func posParts(parts []domainPOS.TreatPart) []PosTreatPartDTO {
	out := make([]PosTreatPartDTO, 0, len(parts))
	for _, p := range parts {
		out = append(out, PosTreatPartDTO{Size: p.Size, Count: p.Count, UnitPrice: p.UnitPrice})
	}
	return out
}

// PosSaleFromDomain converts a stored bill.
func PosSaleFromDomain(s *domainPOS.Sale) PosSaleDTO {
	return PosSaleDTO{
		ID: s.ID, SaleNo: s.SaleNo, ClientRef: s.ClientRef, WarehouseID: s.WarehouseID,
		SellerID: s.SellerID, SellerName: s.SellerName, Lines: posLines(s.Lines),
		Bags: s.Bags, TreatLabel: s.TreatLabel, TreatParts: posParts(s.TreatParts),
		TreatTotal: s.TreatTotal, ItemsTotal: s.ItemsTotal, Subtotal: s.Subtotal,
		Discount: s.Discount, Total: s.Total, PaymentMethod: s.PaymentMethod,
		CashReceived: s.CashReceived, Change: s.Change, Status: s.Status,
		VoidedAt: s.VoidedAt, VoidedBy: s.VoidedBy, VoidReason: s.VoidReason, CreatedAt: s.CreatedAt,
	}
}

// PosBillDTO is a priced cart (quote, or the current price on a conflict).
type PosBillDTO struct {
	Bags       int                 `json:"bags"`
	Lines      []PosSaleLineDTO  `json:"lines"`
	TreatParts []PosTreatPartDTO `json:"treatParts"`
	TreatLabel string              `json:"treatLabel"`
	TreatTotal float64             `json:"treatTotal"`
	ItemsTotal float64             `json:"itemsTotal"`
	Subtotal   float64             `json:"subtotal"`
	Discount   float64             `json:"discount"`
	Total      float64             `json:"total"`
}

// PosBillFromParts converts a priced cart.
func PosBillFromParts(bags int, lines []domainPOS.SaleLine, parts []domainPOS.TreatPart, label string,
	treat, items, subtotal, discount, total float64) PosBillDTO {
	return PosBillDTO{Bags: bags, Lines: posLines(lines), TreatParts: posParts(parts), TreatLabel: label,
		TreatTotal: treat, ItemsTotal: items, Subtotal: subtotal, Discount: discount, Total: total}
}
