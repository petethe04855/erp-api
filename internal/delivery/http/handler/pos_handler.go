package handler

import (
	"errors"
	"strconv"

	"chawy-erp-api/internal/delivery/http/dto"
	usecasePOS "chawy-erp-api/internal/usecase/pos"
	appErrors "chawy-erp-api/pkg/errors"
	"chawy-erp-api/pkg/response"

	"github.com/gofiber/fiber/v2"
)

// PosHandler serves /api/v1/pos for the booth sell screen.
type PosHandler struct {
	uc usecasePOS.Usecase
}

// NewPosHandler builds the handler.
func NewPosHandler(uc usecasePOS.Usecase) *PosHandler {
	return &PosHandler{uc: uc}
}

func posBill(b *usecasePOS.Bill) dto.PosBillDTO {
	return dto.PosBillFromParts(b.Bags, b.Lines, b.TreatParts, b.TreatLabel, b.TreatTotal, b.ItemsTotal, b.Subtotal, b.Discount, b.Total)
}

type posButtonDTO struct {
	SKUID     uint    `json:"skuId"`
	SKUCode   string  `json:"skuCode"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	Color     string  `json:"color,omitempty"`
	Price     float64 `json:"price,omitempty"`
	Available int     `json:"available"`
	Missing   bool    `json:"missing,omitempty"`
}

func posCatalog(c *usecasePOS.Catalog) fiber.Map {
	buttons := make([]posButtonDTO, 0, len(c.Buttons))
	for _, b := range c.Buttons {
		buttons = append(buttons, posButtonDTO(b))
	}
	return fiber.Map{"config": dto.PosConfigFromDomain(c.Config), "buttons": buttons, "updatedAt": c.UpdatedAt, "updatedBy": c.UpdatedBy}
}

func (h *PosHandler) fail(c *fiber.Ctx, err error) error {
	var short *usecasePOS.InsufficientStockError
	if errors.As(err, &short) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"success": false,
			"error":   fiber.Map{"code": "INSUFFICIENT_STOCK", "message": short.Error()},
			"data":    fiber.Map{"shortages": short.Shortages},
		})
	}
	var changed *usecasePOS.PriceChangedError
	if errors.As(err, &changed) {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"success": false,
			"error":   fiber.Map{"code": "PRICE_CHANGED", "message": changed.Error()},
			"data":    fiber.Map{"bill": posBill(changed.Bill)},
		})
	}
	var appErr *appErrors.AppError
	if errors.As(err, &appErr) {
		return response.Error(c, appErr.StatusCode, appErr.Code, appErr.Message)
	}
	return response.InternalServerError(c, "POS request failed")
}

func cartLines(lines []dto.PosCartLine) []usecasePOS.CartLine {
	out := make([]usecasePOS.CartLine, 0, len(lines))
	for _, l := range lines {
		out = append(out, usecasePOS.CartLine{SKUID: l.SKUID, Qty: l.Qty})
	}
	return out
}

// GetCatalog serves GET /pos/catalog: buttons, prices and stock left.
func (h *PosHandler) GetCatalog(c *fiber.Ctx) error {
	cat, err := h.uc.GetCatalog(c.UserContext())
	if err != nil {
		return h.fail(c, err)
	}
	return response.OK(c, posCatalog(cat))
}

// UpdateConfig serves PUT /pos/config (owner).
func (h *PosHandler) UpdateConfig(c *fiber.Ctx) error {
	var req dto.PosConfigDTO
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid JSON body", "VALIDATION_ERROR")
	}
	actor, _ := c.Locals("email").(string)
	cat, err := h.uc.UpdateConfig(c.UserContext(), req.ToDomain(), actor)
	if err != nil {
		return h.fail(c, err)
	}
	return response.OK(c, posCatalog(cat), "POS settings saved")
}

// Quote serves POST /pos/quote: the price of a cart, nothing saved.
func (h *PosHandler) Quote(c *fiber.Ctx) error {
	var req dto.PosQuoteRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid JSON body", "VALIDATION_ERROR")
	}
	bill, err := h.uc.Quote(c.UserContext(), cartLines(req.Lines))
	if err != nil {
		return h.fail(c, err)
	}
	return response.OK(c, posBill(bill))
}

// CreateSale serves POST /pos/sales. A replayed clientRef answers 200 with
// the first bill; a new bill answers 201.
func (h *PosHandler) CreateSale(c *fiber.Ctx) error {
	var req dto.PosSaleRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid JSON body", "VALIDATION_ERROR")
	}
	userID, _ := c.Locals("userID").(uint)
	email, _ := c.Locals("email").(string)
	res, err := h.uc.CreateSale(c.UserContext(), usecasePOS.SaleInput{
		ClientRef: req.ClientRef, Lines: cartLines(req.Lines), PaymentMethod: req.PaymentMethod,
		CashReceived: req.CashReceived, ExpectedTotal: req.ExpectedTotal, SellerID: userID, SellerName: email,
	})
	if err != nil {
		return h.fail(c, err)
	}
	body := fiber.Map{"sale": dto.PosSaleFromDomain(res.Sale), "replayed": res.Replayed}
	if res.Replayed {
		return response.OK(c, body, "Bill already recorded")
	}
	return response.Created(c, body, "Bill recorded")
}

// VoidSale serves POST /pos/sales/:id/void.
func (h *PosHandler) VoidSale(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil || id == 0 {
		return response.BadRequest(c, "Invalid bill id", "VALIDATION_ERROR")
	}
	var req dto.PosVoidRequest
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return response.BadRequest(c, "Invalid JSON body", "VALIDATION_ERROR")
		}
	}
	actor, _ := c.Locals("email").(string)
	sale, err := h.uc.VoidSale(c.UserContext(), uint(id), actor, req.Reason)
	if err != nil {
		return h.fail(c, err)
	}
	return response.OK(c, dto.PosSaleFromDomain(sale), "Bill voided")
}

// ListSales serves GET /pos/sales?date=YYYY-MM-DD (today when empty).
func (h *PosHandler) ListSales(c *fiber.Ctx) error {
	sales, err := h.uc.ListSales(c.UserContext(), c.Query("date"))
	if err != nil {
		return h.fail(c, err)
	}
	out := make([]dto.PosSaleDTO, 0, len(sales))
	for i := range sales {
		out = append(out, dto.PosSaleFromDomain(&sales[i]))
	}
	return response.OK(c, out)
}
