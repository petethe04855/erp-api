package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	domainPOS "chawy-erp-api/internal/domain/pos"
	usecasePOS "chawy-erp-api/internal/usecase/pos"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"
)

type stubPos struct {
	usecasePOS.Usecase
	got    usecasePOS.SaleInput
	result *usecasePOS.SaleResult
	err    error
}

func (s *stubPos) CreateSale(_ context.Context, in usecasePOS.SaleInput) (*usecasePOS.SaleResult, error) {
	s.got = in
	return s.result, s.err
}

func posApp(uc usecasePOS.Usecase) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("userID", uint(7))
		c.Locals("email", "sales@chawy")
		return c.Next()
	})
	app.Post("/pos/sales", NewPosHandler(uc).CreateSale)
	return app
}

func postSale(t *testing.T, app *fiber.App) (int, map[string]any) {
	req := httptest.NewRequest("POST", "/pos/sales", strings.NewReader(
		`{"clientRef":"dev-1","paymentMethod":"cash","cashReceived":500,"lines":[{"skuId":11,"qty":2}]}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	raw, _ := io.ReadAll(res.Body)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	return res.StatusCode, body
}

func TestPosCreateSaleUsesTheLoggedInSeller(t *testing.T) {
	stub := &stubPos{result: &usecasePOS.SaleResult{Sale: &domainPOS.Sale{ID: 1, SaleNo: "BTH-000001", Total: 258}}}
	code, body := postSale(t, posApp(stub))
	require.Equal(t, 201, code)
	require.Equal(t, uint(7), stub.got.SellerID)
	require.Equal(t, "sales@chawy", stub.got.SellerName)
	require.Equal(t, 500.0, *stub.got.CashReceived)
	require.Equal(t, []usecasePOS.CartLine{{SKUID: 11, Qty: 2}}, stub.got.Lines)
	sale := body["data"].(map[string]any)["sale"].(map[string]any)
	require.Equal(t, "BTH-000001", sale["saleNo"])

	stub.result.Replayed = true
	code, _ = postSale(t, posApp(stub))
	require.Equal(t, 200, code)
}

func TestPosCreateSaleShortageIs409WithEveryShortSKU(t *testing.T) {
	stub := &stubPos{err: &usecasePOS.InsufficientStockError{Shortages: []usecasePOS.Shortage{
		{SKUID: 11, SKUCode: "TRT-CHK", Name: "ไก่", Requested: 2, Available: 1},
	}}}
	code, body := postSale(t, posApp(stub))
	require.Equal(t, 409, code)
	require.Equal(t, false, body["success"])
	require.Equal(t, "INSUFFICIENT_STOCK", body["error"].(map[string]any)["code"])
	shortages := body["data"].(map[string]any)["shortages"].([]any)
	require.Len(t, shortages, 1)
}
