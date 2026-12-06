package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"chawy-erp-api/internal/delivery/http/dto"
	domainFinance "chawy-erp-api/internal/domain/finance"
	usecaseFinance "chawy-erp-api/internal/usecase/finance"
	"chawy-erp-api/pkg/gemini"
	"chawy-erp-api/pkg/response"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
)

type FinanceHandler struct {
	usecase   usecaseFinance.Usecase
	geminiKey string
	scanner   *gemini.Scanner
}

func NewFinanceHandler(usecase usecaseFinance.Usecase, geminiKey ...string) *FinanceHandler {
	key := ""
	if len(geminiKey) > 0 {
		key = geminiKey[0]
	}
	return &FinanceHandler{
		usecase:   usecase,
		geminiKey: key,
		scanner:   gemini.NewScanner(),
	}
}

// SlipRoots are the upload roots searched for payment slips. They mirror the
// directories main.go serves under /uploads (own uploads + erp-expense-api's).
var SlipRoots = []string{
	filepath.Join(".", "uploads"),
	filepath.Join("..", "erp-expense-api", "uploads"),
}

// slipFolders are the upload sub-folders that hold payment slips. They are
// blocked from the public /uploads static route and served only via GetSlip.
var slipFolders = map[string]bool{"expenses": true, "incomes": true}

// IsProtectedUploadPath reports whether a /uploads/... request path points at
// a slip folder that must not be served publicly.
func IsProtectedUploadPath(p string) bool {
	clean := strings.ToLower(path.Clean("/" + strings.ReplaceAll(p, `\`, "/")))
	for folder := range slipFolders {
		prefix := "/uploads/" + folder
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

// GetSlip streams a payment slip image to an authenticated owner/accountant.
// GET /finance/slips/:folder/:filename  (e.g. /finance/slips/expenses/expense-123.jpg)
func (h *FinanceHandler) GetSlip(c *fiber.Ctx) error {
	folder := strings.ToLower(c.Params("folder"))
	if !slipFolders[folder] {
		return response.NotFound(c, "Slip not found")
	}
	name := c.Params("filename")
	if name == "" || name != filepath.Base(name) || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return response.BadRequest(c, "Invalid slip filename")
	}

	for _, root := range SlipRoots {
		p := filepath.Join(root, folder, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			c.Set(fiber.HeaderCacheControl, "private, no-store")
			c.Set("X-Content-Type-Options", "nosniff")
			return c.SendFile(p)
		}
	}
	return response.NotFound(c, "Slip not found")
}

// Journal Entries
func (h *FinanceHandler) ListJournalEntries(c *fiber.Ctx) error {
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	from := c.Query("from", "")
	to := c.Query("to", "")
	sourceType := c.Query("source_type", "")
	search := c.Query("search", "")

	entries, total, err := h.usecase.ListJournalEntries(c.Context(), domainFinance.JournalFilter{
		From:       from,
		To:         to,
		SourceType: sourceType,
		Search:     search,
		Page:       page,
		Limit:      limit,
	})
	if err != nil {
		return err
	}

	return response.List(c, dto.NewJournalEntryResponses(entries), page, limit, total)
}

func (h *FinanceHandler) GetJournalEntryByID(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return response.BadRequest(c, "Invalid journal entry ID")
	}

	entry, err := h.usecase.GetJournalEntryByID(c.Context(), uint(id))
	if err != nil {
		return err
	}

	return response.OK(c, dto.NewJournalEntryResponse(entry))
}

// GetExpenseByCode returns one expense by its document code (e.g. EXP-2026-0001),
// used by the General Journal to show the source expense, slip and uploader.
func (h *FinanceHandler) GetExpenseByCode(c *fiber.Ctx) error {
	exp, err := h.usecase.GetExpenseByCode(c.Context(), c.Params("code"))
	if err != nil {
		return err
	}
	return response.OK(c, dto.NewExpenseResponse(exp))
}

// Expenses
func (h *FinanceHandler) ListExpenses(c *fiber.Ctx) error {
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	from := c.Query("from", "")
	to := c.Query("to", "")
	category := c.Query("category", "")
	channel := c.Query("channel", "")
	search := c.Query("search", "")
	status := c.Query("status", "")

	expenses, total, err := h.usecase.ListExpenses(c.Context(), domainFinance.ExpenseFilter{
		From:     from,
		To:       to,
		Category: category,
		Channel:  channel,
		Status:   status,
		Search:   search,
		Page:     page,
		Limit:    limit,
	})
	if err != nil {
		return err
	}

	return response.List(c, dto.NewExpenseResponses(expenses), page, limit, total)
}

func (h *FinanceHandler) CreateExpense(c *fiber.Ctx) error {
	var req dto.CreateExpenseRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid request body")
	}

	createdBy := strings.TrimSpace(req.CreatedBy)
	if createdBy == "" {
		username, _ := c.Locals("email").(string)
		if username == "" {
			username = "system"
		}
		createdBy = username
	}

	exp, err := h.usecase.CreateExpense(c.Context(), usecaseFinance.CreateExpenseInput{
		Date:        req.Date,
		Category:    domainFinance.ExpenseCategory(req.Category),
		Channel:     domainFinance.ExpenseChannel(req.Channel),
		Amount:      req.Amount,
		ProductName: req.ProductName,
		PurchaseURL: req.PurchaseURL,
		SlipURL:     req.SlipURL,
		Vendor:      req.Vendor,
		InvoiceRef:  req.InvoiceRef,
		Description: req.Description,
		CreatedBy:   createdBy,
	})
	if err != nil {
		return err
	}

	return response.Created(c, dto.NewExpenseResponse(exp), "Expense created successfully")
}

// CreateIncome records an income slip submitted from the LINE OA / LIFF app.
func (h *FinanceHandler) CreateIncome(c *fiber.Ctx) error {
	var req dto.CreateIncomeRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid request body")
	}

	inc, err := h.usecase.CreateIncome(c.Context(), usecaseFinance.CreateIncomeInput{
		Date:        req.Date,
		Category:    domainFinance.IncomeCategory(req.Category),
		Channel:     domainFinance.ExpenseChannel(req.Channel),
		Amount:      req.Amount,
		ProductName: req.ProductName,
		PurchaseURL: req.PurchaseURL,
		SlipURL:     req.SlipURL,
		Vendor:      req.Vendor,
		InvoiceRef:  req.InvoiceRef,
		Description: req.Description,
		CreatedBy:   req.CreatedBy,
	})
	if err != nil {
		return err
	}

	return response.OK(c, dto.NewIncomeResponse(inc), "บันทึกรายรับสำเร็จ")
}

func (h *FinanceHandler) UpdateExpense(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return response.BadRequest(c, "Invalid expense ID")
	}

	var req dto.UpdateExpenseRequest
	if err := c.BodyParser(&req); err != nil {
		return response.BadRequest(c, "Invalid request body")
	}

	exp, err := h.usecase.UpdateExpense(c.Context(), uint(id), usecaseFinance.UpdateExpenseInput{
		Date:        req.Date,
		Category:    domainFinance.ExpenseCategory(req.Category),
		Channel:     domainFinance.ExpenseChannel(req.Channel),
		Amount:      req.Amount,
		ProductName: req.ProductName,
		PurchaseURL: req.PurchaseURL,
		SlipURL:     req.SlipURL,
		Vendor:      req.Vendor,
		InvoiceRef:  req.InvoiceRef,
		Description: req.Description,
		CreatedBy:   strings.TrimSpace(req.CreatedBy),
		UpdatedBy:   currentUserEmail(c),
	})
	if err != nil {
		return err
	}

	return response.OK(c, dto.NewExpenseResponse(exp), "Expense updated successfully")
}

// DeleteExpense voids the expense (reverses its journal entry and keeps the
// record with status Voided). The DELETE verb is kept for API compatibility.
// Optional reason: JSON body {"reason": "..."} or ?reason=...
func (h *FinanceHandler) DeleteExpense(c *fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return response.BadRequest(c, "Invalid expense ID")
	}

	var req dto.VoidExpenseRequest
	if len(c.Body()) > 0 {
		_ = c.BodyParser(&req)
	}
	if req.Reason == "" {
		req.Reason = c.Query("reason", "")
	}

	exp, err := h.usecase.VoidExpense(c.Context(), uint(id), currentUserEmail(c), req.Reason)
	if err != nil {
		return err
	}

	return response.OK(c, dto.NewExpenseResponse(exp), "Expense voided successfully")
}

func currentUserEmail(c *fiber.Ctx) string {
	email, _ := c.Locals("email").(string)
	return strings.TrimSpace(email)
}

// ScanReceipt handles uploading receipt/slip image and running Gemini Vision OCR.
func (h *FinanceHandler) ScanReceipt(c *fiber.Ctx) error {
	return h.scanSlip(c, "expenses", "expense", "วิเคราะห์ข้อมูลจากใบเสร็จสำเร็จ")
}

// ScanIncomeSlip handles uploading an income slip image and running Gemini
// Vision OCR. Served publicly for the LINE OA / erp-expense-upload /income page.
func (h *FinanceHandler) ScanIncomeSlip(c *fiber.Ctx) error {
	return h.scanSlip(c, "incomes", "income", "วิเคราะห์ข้อมูลจากสลิปรายรับสำเร็จ")
}

const maxSlipFileSize = 10 * 1024 * 1024 // 10MB

const (
	errSlipTooLarge = "ขนาดไฟล์เกินกำหนด (ต้องไม่เกิน 10 MB)"
	errSlipBadType  = "รองรับเฉพาะไฟล์ .png, .jpg, .jpeg, .webp หรือ .pdf เท่านั้น"
	errSlipFakePDF  = "ไฟล์ .pdf ไม่ถูกต้อง (เนื้อหาไม่ใช่ PDF)"
)

// slipMimeTypes maps the accepted slip/receipt extensions to the MIME type sent to Gemini.
var slipMimeTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".pdf":  "application/pdf",
}

// validateSlipFile checks the extension and size of an uploaded slip and, for
// .pdf, sniffs the content so a renamed non-PDF file is rejected. It returns
// the MIME type to send to Gemini.
func validateSlipFile(filename string, data []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	mimeType, ok := slipMimeTypes[ext]
	if !ok {
		return "", errors.New(errSlipBadType)
	}
	if len(data) > maxSlipFileSize {
		return "", errors.New(errSlipTooLarge)
	}
	detected := strings.Split(http.DetectContentType(data), ";")[0]
	if detected == "image/jpg" {
		detected = "image/jpeg"
	}
	if ext == ".pdf" && detected != "application/pdf" {
		return "", errors.New(errSlipFakePDF)
	}
	if ext != ".pdf" && detected != mimeType {
		return "", errors.New(errSlipBadType)
	}
	return mimeType, nil
}

// scanSlip reads a multipart slip image or PDF, stores it under ./uploads/<folder>
// and returns the Gemini-OCR fields plus the stored slip_url.
func (h *FinanceHandler) scanSlip(c *fiber.Ctx, folder, prefix, successMsg string) error {
	file, err := c.FormFile("image")
	if err != nil {
		file, err = c.FormFile("slip")
		if err != nil {
			file, err = c.FormFile("file")
			if err != nil {
				return response.BadRequest(c, "กรุณาแนบไฟล์รูปภาพสลิปหรือใบเสร็จ (image หรือ slip)")
			}
		}
	}

	if file.Size > maxSlipFileSize {
		return response.BadRequest(c, errSlipTooLarge)
	}

	ext := strings.ToLower(filepath.Ext(file.Filename))
	if _, ok := slipMimeTypes[ext]; !ok {
		return response.BadRequest(c, errSlipBadType)
	}

	f, err := file.Open()
	if err != nil {
		return response.BadRequest(c, "ไม่สามารถเปิดไฟล์ได้")
	}
	defer f.Close()

	fileBytes, err := io.ReadAll(io.LimitReader(f, maxSlipFileSize+1))
	if err != nil {
		return response.BadRequest(c, "ไม่สามารถอ่านข้อมูลไฟล์ได้")
	}

	mimeType, err := validateSlipFile(file.Filename, fileBytes)
	if err != nil {
		return response.BadRequest(c, err.Error())
	}

	if strings.TrimSpace(h.geminiKey) == "" {
		return response.BadRequest(c, "ระบบ AI สแกนใบเสร็จยังไม่พร้อมใช้งาน กรุณาติดต่อผู้ดูแลระบบ")
	}

	// Save file locally to ./uploads/<folder>
	targetDir := filepath.Join(".", "uploads", folder)
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		return response.InternalServerError(c, "ไม่สามารถสร้างโฟลเดอร์สำหรับจัดเก็บรูปภาพได้")
	}

	filename := fmt.Sprintf("%s-%d-%s%s", prefix, time.Now().UnixNano(), uuid.New().String()[:8], ext)
	savedPath := filepath.Join(targetDir, filename)
	if err := os.WriteFile(savedPath, fileBytes, 0644); err != nil {
		return response.InternalServerError(c, "ไม่สามารถบันทึกไฟล์รูปภาพได้")
	}

	slipURL := fmt.Sprintf("/uploads/%s/%s", folder, filename)

	ctx, cancel := context.WithTimeout(c.UserContext(), 90*time.Second)
	defer cancel()

	scanResult, err := h.scanner.ScanReceipt(ctx, h.geminiKey, fileBytes, mimeType)
	if err != nil {
		_ = os.Remove(savedPath)
		return response.BadRequest(c, "AI สแกนรูปภาพไม่สำเร็จ กรุณาลองใหม่อีกครั้งหรือกรอกข้อมูลด้วยตนเอง")
	}

	type ScanResponse struct {
		*gemini.ReceiptData
		SlipURL string `json:"slip_url"`
	}

	return response.OK(c, ScanResponse{
		ReceiptData: scanResult,
		SlipURL:     slipURL,
	}, successMsg)
}

// Reports
func (h *FinanceHandler) GetGeneralLedger(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")
	accountID, _ := strconv.ParseUint(c.Query("account_id", "0"), 10, 32)

	rows, err := h.usecase.GetGeneralLedger(c.Context(), from, to, uint(accountID))
	if err != nil {
		return err
	}

	return response.OK(c, rows)
}

func (h *FinanceHandler) GetTrialBalance(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")

	rows, err := h.usecase.GetTrialBalance(c.Context(), from, to)
	if err != nil {
		return err
	}

	return response.OK(c, rows)
}

func (h *FinanceHandler) GetProfitAndLoss(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")
	channel := c.Query("channel", "")

	report, err := h.usecase.GetProfitAndLoss(c.Context(), from, to, channel)
	if err != nil {
		return err
	}

	return response.OK(c, report)
}

func (h *FinanceHandler) GetRevenueByChannel(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")

	report, err := h.usecase.GetRevenueByChannel(c.Context(), from, to)
	if err != nil {
		return err
	}

	return response.OK(c, report)
}

// Helper to stream excel file
func streamExcelFile(c *fiber.Ctx, filename string, f *excelize.File) error {
	c.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	return f.Write(c.Response().BodyWriter())
}

// Exports (.xlsx)
func (h *FinanceHandler) ExportJournal(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")
	sourceType := c.Query("source_type", "")

	entries, _, err := h.usecase.ListJournalEntries(c.Context(), domainFinance.JournalFilter{
		From:       from,
		To:         to,
		SourceType: sourceType,
		Limit:      5000,
	})
	if err != nil {
		return err
	}

	f := excelize.NewFile()
	defer f.Close()
	sheet := "Journal Entries"
	f.SetSheetName("Sheet1", sheet)

	headers := []interface{}{"Date", "Code", "Source Type", "Source Ref", "Description", "Account Code", "Account Name", "Debit", "Credit", "Channel", "Status"}
	f.SetSheetRow(sheet, "A1", &headers)

	rowIdx := 2
	for _, entry := range entries {
		for _, line := range entry.Lines {
			row := []interface{}{
				entry.Date,
				entry.Code,
				entry.SourceType,
				entry.SourceRef,
				entry.Description,
				line.AccountCode,
				line.AccountName,
				line.Debit,
				line.Credit,
				line.Channel,
				string(entry.Status),
			}
			cell := fmt.Sprintf("A%d", rowIdx)
			f.SetSheetRow(sheet, cell, &row)
			rowIdx++
		}
	}

	filename := fmt.Sprintf("journal-export-%s.xlsx", time.Now().Format("2006-01-02"))
	return streamExcelFile(c, filename, f)
}

func (h *FinanceHandler) ExportExpenses(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")
	category := c.Query("category", "")
	channel := c.Query("channel", "")

	expenses, _, err := h.usecase.ListExpenses(c.Context(), domainFinance.ExpenseFilter{
		From:     from,
		To:       to,
		Category: category,
		Channel:  channel,
		Limit:    5000,
	})
	if err != nil {
		return err
	}

	f := excelize.NewFile()
	defer f.Close()
	sheet := "Expenses"
	f.SetSheetName("Sheet1", sheet)

	headers := []interface{}{"Date", "Code", "Product", "Category", "Channel", "Amount", "Purchase URL", "Slip URL", "Vendor", "Invoice Ref", "Description", "Created By", "Status", "Voided By", "Void Reason"}
	f.SetSheetRow(sheet, "A1", &headers)

	rowIdx := 2
	for _, exp := range expenses {
		row := []interface{}{
			exp.Date,
			exp.Code,
			exp.ProductName,
			string(exp.Category),
			string(exp.Channel),
			exp.Amount,
			exp.PurchaseURL,
			exp.SlipURL,
			exp.Vendor,
			exp.InvoiceRef,
			exp.Description,
			exp.CreatedBy,
			string(exp.Status),
			exp.VoidedBy,
			exp.VoidReason,
		}
		cell := fmt.Sprintf("A%d", rowIdx)
		f.SetSheetRow(sheet, cell, &row)
		rowIdx++
	}

	filename := fmt.Sprintf("expenses-export-%s.xlsx", time.Now().Format("2006-01-02"))
	return streamExcelFile(c, filename, f)
}

func (h *FinanceHandler) ExportPnL(c *fiber.Ctx) error {
	from := c.Query("from", "")
	to := c.Query("to", "")
	channel := c.Query("channel", "")

	pnl, err := h.usecase.GetProfitAndLoss(c.Context(), from, to, channel)
	if err != nil {
		return err
	}

	f := excelize.NewFile()
	defer f.Close()
	sheet := "Profit & Loss"
	f.SetSheetName("Sheet1", sheet)

	f.SetSheetRow(sheet, "A1", &[]interface{}{"Profit & Loss Report"})
	f.SetSheetRow(sheet, "A2", &[]interface{}{fmt.Sprintf("Period: %s to %s", from, to)})
	f.SetSheetRow(sheet, "A4", &[]interface{}{"Item", "Amount (THB)"})
	f.SetSheetRow(sheet, "A5", &[]interface{}{"Total Revenue", pnl.Revenue})
	f.SetSheetRow(sheet, "A6", &[]interface{}{"Cost of Goods Sold (COGS)", pnl.COGS})
	f.SetSheetRow(sheet, "A7", &[]interface{}{"Gross Profit", pnl.GrossProfit})
	f.SetSheetRow(sheet, "A8", &[]interface{}{"Operating Expenses", pnl.OperatingExpense})
	f.SetSheetRow(sheet, "A9", &[]interface{}{"Net Profit", pnl.NetProfit})

	filename := fmt.Sprintf("pnl-export-%s.xlsx", time.Now().Format("2006-01-02"))
	return streamExcelFile(c, filename, f)
}
