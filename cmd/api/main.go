package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"chawy-erp-api/config"
	"chawy-erp-api/internal/delivery/http/handler"
	"chawy-erp-api/internal/delivery/http/middleware"
	"chawy-erp-api/internal/delivery/http/route"
	domainAuth "chawy-erp-api/internal/domain/auth"
	domainBundle "chawy-erp-api/internal/domain/bundle"
	domainCustomer "chawy-erp-api/internal/domain/customer"
	domainFinance "chawy-erp-api/internal/domain/finance"
	domainFormula "chawy-erp-api/internal/domain/formula"
	domainInvoice "chawy-erp-api/internal/domain/invoice"
	domainLive "chawy-erp-api/internal/domain/live"
	domainOrder "chawy-erp-api/internal/domain/order"
	domainPurchasing "chawy-erp-api/internal/domain/purchasing"
	domainQuotation "chawy-erp-api/internal/domain/quotation"
	domainSalesReturn "chawy-erp-api/internal/domain/salesreturn"
	domainSeq "chawy-erp-api/internal/domain/sequence"
	domainPermission "chawy-erp-api/internal/domain/permission"
	domainSettings "chawy-erp-api/internal/domain/settings"
	domainShopee "chawy-erp-api/internal/domain/shopee"
	domainSKU "chawy-erp-api/internal/domain/sku"
	domainStock "chawy-erp-api/internal/domain/stock"
	domainCRMIntegration "chawy-erp-api/internal/domain/crmintegration"
	domainBooth "chawy-erp-api/internal/domain/booth"
	domainStockOut "chawy-erp-api/internal/domain/stockout"
	domainTikTok "chawy-erp-api/internal/domain/tiktok"
	"chawy-erp-api/internal/repository/postgres"
	usecaseAuth "chawy-erp-api/internal/usecase/auth"
	usecaseBundle "chawy-erp-api/internal/usecase/bundle"
	usecaseCatalog "chawy-erp-api/internal/usecase/catalog"
	usecaseCRM "chawy-erp-api/internal/usecase/crm"
	usecaseCRMIntegration "chawy-erp-api/internal/usecase/crmintegration"
	usecaseBooth "chawy-erp-api/internal/usecase/booth"
	usecaseStockOut "chawy-erp-api/internal/usecase/stockout"
	usecaseCustomer "chawy-erp-api/internal/usecase/customer"
	usecaseFinance "chawy-erp-api/internal/usecase/finance"
	usecaseFormula "chawy-erp-api/internal/usecase/formula"
	usecaseInvoice "chawy-erp-api/internal/usecase/invoice"
	usecaseLive "chawy-erp-api/internal/usecase/live"
	usecaseOrder "chawy-erp-api/internal/usecase/order"
	usecasePurchasing "chawy-erp-api/internal/usecase/purchasing"
	usecaseQuotation "chawy-erp-api/internal/usecase/quotation"
	usecaseReport "chawy-erp-api/internal/usecase/report"
	usecaseSA "chawy-erp-api/internal/usecase/salesanalytics"
	usecaseSalesReturn "chawy-erp-api/internal/usecase/salesreturn"
	usecaseSeq "chawy-erp-api/internal/usecase/sequence"
	usecasePermission "chawy-erp-api/internal/usecase/permission"
	usecaseSettings "chawy-erp-api/internal/usecase/settings"
	usecaseShopee "chawy-erp-api/internal/usecase/shopee"
	usecaseSKU "chawy-erp-api/internal/usecase/sku"
	usecaseStock "chawy-erp-api/internal/usecase/stock"
	usecaseTikTok "chawy-erp-api/internal/usecase/tiktok"
	"chawy-erp-api/pkg/database"
	"chawy-erp-api/pkg/mailer"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/helmet"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func main() {
	// 1. Load configuration
	cfg := config.LoadConfig()

	// FULL-02: refuse to start production without a real JWT secret
	if err := cfg.Validate(); err != nil {
		log.Fatalf("[FATAL] Invalid configuration: %v", err)
	}

	// 2. Database Connection
	db, err := database.NewConnection(cfg)
	if err != nil {
		log.Fatalf("[FATAL] Could not connect to database: %v", err)
	}

	// 2.9 Pre-migration: preserve legacy varchar sales_returns.created_by as
	// created_by_legacy before AutoMigrate introduces bigint created_by.
	if err := db.Exec(`
		DO $$
		BEGIN
			IF EXISTS (
				SELECT 1
				FROM information_schema.columns
				WHERE table_name = 'sales_returns'
				  AND column_name = 'created_by'
				  AND data_type IN ('character varying', 'text', 'character')
			) AND NOT EXISTS (
				SELECT 1
				FROM information_schema.columns
				WHERE table_name = 'sales_returns'
				  AND column_name = 'created_by_legacy'
			) THEN
				ALTER TABLE sales_returns RENAME COLUMN created_by TO created_by_legacy;
			END IF;
		END $$;
	`).Error; err != nil {
		log.Printf("[WARN] sales_returns.created_by pre-migration failed: %v", err)
	}

	// 3. Database Auto Migration
	if err := db.AutoMigrate(
		&domainAuth.User{},
		&domainSKU.SKU{},
		&domainSKU.SKUAccessory{},
		&domainSKU.SKUCostHistory{},
		&domainShopee.ShopeeOrder{},
		&domainShopee.ShopeeOrderItem{},
		&domainShopee.ShopeeIncome{},
		&domainShopee.ShopeeOrderRepair{},
		&domainBundle.BundleItem{},
		&domainStock.Stock{},
		&domainStock.StockLot{},
		&domainStock.StockMovement{},
		&domainCustomer.Customer{},
		&domainOrder.Order{},
		&domainOrder.OrderItem{},
		&domainPurchasing.Supplier{},
		&domainPurchasing.PurchaseOrder{},
		&domainPurchasing.POItem{},
		&domainPurchasing.GoodsReceive{},
		&domainPurchasing.GoodsReceiveItem{},
		&domainQuotation.Quotation{},
		&domainQuotation.QuotationLine{},
		&domainInvoice.Invoice{},
		&domainTikTok.TiktokConnection{},
		&domainTikTok.TiktokOAuthState{},
		&domainTikTok.TiktokWebhookEvent{},
		&domainTikTok.TiktokSyncRun{},
		&domainTikTok.TiktokOrder{},
		&domainTikTok.TiktokOrderItem{},
		&domainTikTok.SKUMapping{},
		&domainTikTok.SyncLog{},
		&domainSettings.CompanySettings{},
		&domainSettings.NotificationSettings{},
		&domainSettings.ModuleSettings{},
		&domainSettings.LivePayrollSettings{},
		&domainFinance.Account{},
		&domainFinance.AccountMapping{},
		&domainFinance.JournalEntry{},
		&domainFinance.JournalLine{},
		&domainFinance.Expense{},
		&domainFinance.Income{},
		&domainLive.LiveSession{},
		&domainLive.ContentItem{},
		&domainFormula.InventoryFormula{},
		&domainFormula.InventoryFormulaItem{},
		&domainSalesReturn.SalesReturn{},
		&domainSalesReturn.SalesReturnLine{},
		&domainSeq.DocumentSequence{},
		&domainCRMIntegration.GoodsIssue{},
		&domainBooth.ConfigRecord{},
		&domainBooth.Sale{},
		&domainStockOut.ConfigRecord{},
		&domainStockOut.Batch{},
		&domainPermission.RolePermission{},
	); err != nil {
		// Fail-closed: running on an incompatible schema causes partial data
		// failures at runtime; it is safer to refuse to start.
		log.Fatalf("[FATAL] AutoMigrate failed: %v", err)
	}

	// 3.0 Migration: Reset SKU bundle flag to Finished Product and clear legacy bundle items
	// according to the TikTok Order Inventory Deduction spec:
	// "ล้างความสัมพันธ์ Bundle เดิมและเปลี่ยน SKU แบบ Bundle เป็น Finished Product"
	if err := db.Exec(`
		UPDATE skus SET is_bundle = false WHERE is_bundle = true;
		DELETE FROM bundle_items;
	`).Error; err != nil {
		log.Printf("[WARN] Bundle cleanup migration note: %v", err)
	}

	// 3.0 Column compatibility migration for stocks and stock_movements
	if err := db.Exec(`
		DO $$ 
		BEGIN 
			IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='stocks' AND column_name='sk_uid') THEN
				ALTER TABLE stocks ADD COLUMN IF NOT EXISTS sku_id bigint;
				ALTER TABLE stocks ALTER COLUMN sk_uid DROP NOT NULL;
				UPDATE stocks SET sku_id = sk_uid WHERE sku_id IS NULL AND sk_uid IS NOT NULL;
				UPDATE stocks SET sk_uid = sku_id WHERE sk_uid IS NULL AND sku_id IS NOT NULL;
			END IF;
			IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='stock_movements' AND column_name='sk_uid') THEN
				ALTER TABLE stock_movements ADD COLUMN IF NOT EXISTS sku_id bigint;
				ALTER TABLE stock_movements ALTER COLUMN sk_uid DROP NOT NULL;
				UPDATE stock_movements SET sku_id = sk_uid WHERE sku_id IS NULL AND sk_uid IS NOT NULL;
				UPDATE stock_movements SET sk_uid = sku_id WHERE sk_uid IS NULL AND sku_id IS NOT NULL;
			END IF;
		END $$;
	`).Error; err != nil {
		log.Fatalf("[FATAL] Compatibility migration failed: %v", err)
	}

	// 3.2 TikTok CRM Province index migration
	if err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_tiktok_orders_date_province_status 
		ON tiktok_orders(date, recipient_province, status);
	`).Error; err != nil {
		log.Printf("[WARN] Failed to create idx_tiktok_orders_date_province_status: %v", err)
	}

	// 3.1 Seed initial admin user only in development (FULL-01)
	seedDefaultAdmin(db, cfg.Environment)
	seedDefaultAccounts(db)

	// 4. Dependency Injection - Repositories
	authRepo := postgres.NewAuthRepository(db)
	skuRepo := postgres.NewSKURepository(db)
	bundleRepo := postgres.NewBundleRepository(db)
	formulaRepo := postgres.NewFormulaRepository(db)
	stockRepo := postgres.NewStockRepository(db)
	customerRepo := postgres.NewCustomerRepository(db)
	orderRepo := postgres.NewOrderRepository(db)
	purchasingRepo := postgres.NewPurchasingRepository(db)
	invoiceRepo := postgres.NewInvoiceRepository(db)
	tiktokRepo := postgres.NewTikTokRepository(db)
	settingsRepo := postgres.NewSettingsRepository(db)
	salesReturnRepo := postgres.NewSalesReturnRepository(db)
	sequenceRepo := postgres.NewSequenceRepository(db)
	crmRepo := postgres.NewCRMRepository(db)
	reportRepo := postgres.NewReportRepository(db)
	financeRepo := postgres.NewFinanceRepository(db)

	// 5. Dependency Injection - Usecases
	txManager := database.NewTxManager(db)
	sequenceUsecase := usecaseSeq.NewSequenceUsecase(sequenceRepo)

	appMailer := mailer.NewMailer(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUsername, cfg.SMTPPassword, cfg.EmailSend)
	authUsecase := usecaseAuth.NewAuthUsecase(authRepo, cfg.JWTSecret, cfg.JWTExpHours, appMailer)
	skuUsecase := usecaseSKU.NewSKUUsecaseWithStock(skuRepo, stockRepo)

	bundleUsecase := usecaseBundle.NewBundleUsecase(bundleRepo, skuRepo, stockRepo)
	formulaUsecase := usecaseFormula.NewFormulaUsecase(formulaRepo, skuRepo, stockRepo)
	stockUsecase := usecaseStock.NewStockUsecaseWithDeps(stockRepo, skuRepo, txManager)
	customerUsecase := usecaseCustomer.NewCustomerUsecase(customerRepo)
	orderUsecase := usecaseOrder.NewOrderUsecase(db, orderRepo, skuRepo, bundleRepo, formulaRepo, stockRepo, financeRepo, sequenceUsecase)
	purchasingUsecase := usecasePurchasing.NewPurchasingUsecaseWithTx(db, purchasingRepo, skuRepo, stockRepo, txManager, sequenceUsecase)
	invoiceUsecase := usecaseInvoice.NewInvoiceUsecaseWithCustomer(invoiceRepo, orderRepo, customerRepo, txManager, sequenceUsecase)
	reportUsecase := usecaseReport.NewReportUsecase(reportRepo)
	tiktokUsecase := usecaseTikTok.NewTikTokUsecase(cfg, db, tiktokRepo, orderRepo, formulaRepo, skuRepo, bundleRepo, stockRepo)
	settingsUsecase := usecaseSettings.NewSettingsUsecase(settingsRepo)
	permissionUsecase := usecasePermission.NewUsecase(postgres.NewPermissionRepository(db))
	financeUsecase := usecaseFinance.NewFinanceUsecaseWithSequence(financeRepo, txManager, sequenceUsecase)
	quotationRepo := postgres.NewQuotationRepository(db)
	quotationUsecase := usecaseQuotation.NewQuotationUsecaseFull(quotationRepo, skuRepo, orderRepo, txManager, stockRepo, bundleRepo, formulaRepo, sequenceUsecase)
	liveRepo := postgres.NewLiveRepository(db)
	liveUsecase := usecaseLive.NewLiveUsecase(db, liveRepo, settingsRepo, authRepo)
	salesReturnUsecase := usecaseSalesReturn.NewSalesReturnUsecase(db, salesReturnRepo, orderRepo, invoiceRepo, skuRepo, stockRepo, formulaRepo, financeUsecase, sequenceUsecase)

	// Shopee & SKU Cost History UseCases & Repos
	skuCostHistoryRepo := postgres.NewSKUCostHistoryRepository(db)
	skuCostHistoryUsecase := usecaseSKU.NewCostHistoryUsecase(skuCostHistoryRepo, skuRepo)
	shopeeOrderRepo := postgres.NewShopeeOrderRepository(db)
	shopeeIncomeRepo := postgres.NewShopeeIncomeRepository(db)
	shopeeOrderUsecase := usecaseShopee.NewOrderUsecase(shopeeOrderRepo)
	shopeeIncomeUsecase := usecaseShopee.NewIncomeUsecase(shopeeIncomeRepo)
	shopeeMatchingUsecase := usecaseShopee.NewMatchingUsecase(shopeeIncomeRepo, shopeeOrderRepo, skuCostHistoryUsecase)
	shopeeDashboardUsecase := usecaseShopee.NewDashboardUsecase(shopeeMatchingUsecase)
	crmUsecase := usecaseCRM.NewUsecase(crmRepo)
	salesAnalyticsUsecase := usecaseSA.NewUsecase(postgres.NewSalesAnalyticsRepository(db),
		usecaseSA.WithFlavorSources(formulaRepo, skuRepo))

	// 6. Dependency Injection - Handlers
	authHdl := handler.NewAuthHandler(authUsecase)
	skuHdl := handler.NewSKUHandler(skuUsecase)
	bundleHdl := handler.NewBundleHandler(bundleUsecase)
	formulaHdl := handler.NewFormulaHandler(formulaUsecase)
	stockHdl := handler.NewStockHandler(stockUsecase)
	customerHdl := handler.NewCustomerHandler(customerUsecase)
	orderHdl := handler.NewOrderHandler(orderUsecase)
	purchasingHdl := handler.NewPurchasingHandler(purchasingUsecase)
	invoiceHdl := handler.NewInvoiceHandler(invoiceUsecase, settingsUsecase)
	reportHdl := handler.NewReportHandler(reportUsecase)
	financeHdl := handler.NewFinanceHandler(financeUsecase, cfg.GeminiAPIKey)
	// Catalog (workspace product catalog) — Phase 4: handler no longer touches
	// the database; all SQL lives in the catalog repository.
	catalogRepo := postgres.NewCatalogRepository(db)
	catalogUsecase := usecaseCatalog.NewCatalogUsecase(catalogRepo, skuRepo, txManager)

	workspaceHdl := handler.NewWorkspaceHandler(catalogUsecase, orderUsecase, quotationUsecase, stockUsecase, bundleUsecase, purchasingUsecase, invoiceUsecase, customerUsecase, settingsUsecase)

	tiktokHdl := handler.NewTikTokHandler(tiktokUsecase)
	settingsHdl := handler.NewSettingsHandler(settingsUsecase)
	permissionHdl := handler.NewPermissionHandler(permissionUsecase)
	uploadHdl := handler.NewUploadHandler()
	liveHdl := handler.NewLiveHandler(liveUsecase)
	salesReturnHdl := handler.NewSalesReturnHandler(salesReturnUsecase)
	shopeeHdl := handler.NewShopeeHandler(shopeeOrderUsecase, shopeeIncomeUsecase, shopeeMatchingUsecase, shopeeDashboardUsecase)
	shopeeInsightHdl := handler.NewShopeeInsightHandler(usecaseShopee.NewInsightUsecase(postgres.NewShopeeInsightRepository(db)))
	skuCostHistoryHdl := handler.NewSKUCostHistoryHandler(skuCostHistoryUsecase)
	crmHdl := handler.NewCRMHandler(crmUsecase)
	salesAnalyticsHdl := handler.NewSalesAnalyticsHandler(salesAnalyticsUsecase)
	crmIntegrationHdl := handler.NewCRMIntegrationHandler(usecaseCRMIntegration.New(
		skuRepo, stockRepo, postgres.NewCRMIntegrationRepository(db), txManager))
	boothHdl := handler.NewBoothHandler(usecaseBooth.New(
		postgres.NewBoothRepository(db), skuRepo, stockRepo, txManager))
	stockOutBroker := usecaseStockOut.NewBroker()
	stockOutHdl := handler.NewStockOutHandler(usecaseStockOut.New(
		postgres.NewStockOutRepository(db), skuRepo, stockRepo, txManager,
		usecaseStockOut.WithBroker(stockOutBroker),
		usecaseStockOut.WithNotifier(usecaseStockOut.NewEmailNotifier(authRepo, appMailer)),
	), stockOutBroker)

	// 7. Initialize Fiber App
	app := fiber.New(fiber.Config{
		AppName:      "Chawy ERP API - Clean Architecture v2",
		ErrorHandler: middleware.GlobalErrorHandler,
		BodyLimit:    10 * 1024 * 1024, // 10MB for image uploads
	})

	// 8. Global Middlewares
	app.Use(recover.New())
	app.Use(helmet.New(helmet.Config{
		// Allow frontend (erp-web-v2 / erp-expense-upload) on another origin to embed /uploads images
		CrossOriginResourcePolicy: "cross-origin",
	}))
	app.Use(logger.New(logger.Config{
		Format: "[${time}] ${status} - ${latency} ${method} ${path}\n",
	}))
	allowedOrigins := cfg.AllowedOrigins
	if allowedOrigins == "" {
		allowedOrigins = "http://localhost:3000,http://localhost:3001,http://localhost:8082,http://127.0.0.1:8082,http://localhost:8083,http://127.0.0.1:8083,http://127.0.0.1:3000,http://127.0.0.1:3001"
	} else if cfg.Environment != "production" {
		if !strings.Contains(allowedOrigins, "8082") {
			allowedOrigins += ",http://localhost:8082,http://127.0.0.1:8082"
		}
		if !strings.Contains(allowedOrigins, "8083") {
			allowedOrigins += ",http://localhost:8083,http://127.0.0.1:8083"
		}
	}

	// In development, allow any origin (e.g. access via LAN IP from other
	// devices). Auth is Authorization-header based (no cookies), so credentials
	// mode is not required and the strict whitelist applies only in production.
	corsAllowCredentials := true
	if cfg.Environment != "production" {
		allowedOrigins = "*"
		corsAllowCredentials = false
	}

	app.Use(cors.New(cors.Config{
		AllowOrigins:     allowedOrigins,
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization, X-Requested-With, Cache-Control, Pragma",
		AllowMethods:     "GET, POST, PUT, DELETE, OPTIONS, PATCH",
		AllowCredentials: corsAllowCredentials,
	}))

	// Payment slips (/uploads/expenses, /uploads/incomes) contain bank details and
	// amounts, so they are NOT served publicly. Owner/accountant fetch them via the
	// authenticated GET /api/v1/finance/slips/:folder/:filename route instead.
	app.Use("/uploads", func(c *fiber.Ctx) error {
		if handler.IsProtectedUploadPath(c.Path()) {
			return c.SendStatus(fiber.StatusNotFound)
		}
		return c.Next()
	})

	// Serve uploaded files statically (from own directory and shared expense upload directory)
	app.Static("/uploads", "./uploads")
	app.Static("/uploads", "../erp-expense-api/uploads")

	// 9. Register Routes
	route.RegisterRoutes(route.Config{
		App:                   app,
		AuthHandler:           authHdl,
		SKUHandler:            skuHdl,
		BundleHandler:         bundleHdl,
		FormulaHandler:        formulaHdl,
		StockHandler:          stockHdl,
		CustomerHandler:       customerHdl,
		OrderHandler:          orderHdl,
		PurchasingHandler:     purchasingHdl,
		InvoiceHandler:        invoiceHdl,
		ReportHandler:         reportHdl,
		FinanceHandler:        financeHdl,
		WorkspaceHandler:      workspaceHdl,
		TikTokHandler:         tiktokHdl,
		SettingsHandler:       settingsHdl,
		UploadHandler:         uploadHdl,
		LiveHandler:           liveHdl,
		SalesReturnHandler:    salesReturnHdl,
		ShopeeHandler:         shopeeHdl,
		ShopeeInsightHandler:  shopeeInsightHdl,
		SKUCostHistoryHandler: skuCostHistoryHdl,
		CRMHandler:            crmHdl,
		SalesAnalyticsHandler: salesAnalyticsHdl,
		CRMIntegrationHandler: crmIntegrationHdl,
		BoothHandler:          boothHdl,
		StockOutHandler:       stockOutHdl,
		PermissionHandler:     permissionHdl,
		AccessChecker:         permissionUsecase,
		CRMServiceToken:       cfg.CRMServiceToken,
		JWTSecret:             cfg.JWTSecret,
		UserStatusLoader:      authRepo,
	})

	// 9.1 Start Background TikTok Sync Scheduler
	startTiktokSyncScheduler(cfg, tiktokUsecase)

	// 10. Start Server
	if cfg.Port == "" || cfg.Port == "0" {
		log.Printf("[WARN] Invalid PORT (%q) from environment; falling back to 8084", cfg.Port)
		cfg.Port = "8084"
	}
	log.Printf("[INFO] Server starting on port %s...", cfg.Port)
	if err := app.Listen(":" + cfg.Port); err != nil {
		log.Fatalf("[FATAL] Server terminated unexpectedly: %v", err)
	}
}

func startTiktokSyncScheduler(cfg *config.Config, tiktokUsecase usecaseTikTok.Usecase) {
	intervalMinutes, _ := strconv.Atoi(cfg.TikTokSyncIntervalMinutes)
	if intervalMinutes <= 0 || cfg.TikTokAppKey == "" {
		return
	}
	interval := time.Duration(intervalMinutes) * time.Minute
	go func() {
		log.Printf("[INFO] Background TikTok sync scheduler started (interval: %v)", interval)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			ctx := context.Background()
			res, err := tiktokUsecase.SyncOrders(ctx, 1)
			if err != nil {
				log.Printf("[WARN] Background TikTok sync error: %v", err)
			} else {
				log.Printf("[INFO] Background TikTok sync finished: %d orders synced, %d stock deducted", res.Synced, res.StockDeducted)
			}
		}
	}()
}

// seedDefaultAdmin creates development-only admin accounts when the users
// table is empty. FULL-01: never runs in production, never logs credentials.
func seedDefaultAdmin(db *gorm.DB, environment string) {
	if environment == "production" {
		log.Println("[INFO] Skipping default admin seed in production; use a bootstrap step to create the first owner account")
		return
	}

	var count int64
	db.Model(&domainAuth.User{}).Count(&count)
	if count > 0 {
		return
	}

	devPassword := os.Getenv("DEV_SEED_PASSWORD")
	if devPassword == "" {
		devPassword = "admin123"
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(devPassword), bcrypt.DefaultCost)
	if err != nil {
		log.Printf("[WARN] Failed to hash admin password: %v", err)
		return
	}
	hashedStr := string(hashed)
	defaultUsers := []domainAuth.User{
		{
			Email: "admin@example.com",
			Name:  "Admin System",
			// Must be a role accepted by isValidRole() (owner/sales/warehouse/accountant);
			// "admin" is not a valid role and would break role-based UI filtering.
			Role:     "owner",
			Password: hashedStr,
		},
		{
			Email:    "admin@mail.com",
			Name:     "Admin Mail",
			Role:     "owner",
			Password: hashedStr,
		},
	}
	for _, u := range defaultUsers {
		if err := db.Create(&u).Error; err != nil {
			log.Printf("[WARN] Failed to seed user %s: %v", u.Email, err)
		}
	}
	log.Println("[INFO] Development seed complete: created default admin accounts (never run in production; override password via DEV_SEED_PASSWORD)")
}

// seedDefaultAccounts initializes standard Chart of Accounts if empty.
func seedDefaultAccounts(db *gorm.DB) {
	var count int64
	db.Model(&domainFinance.Account{}).Count(&count)
	if count > 0 {
		return
	}

	accounts := []domainFinance.Account{
		{Code: "1100", Name: "เงินสด (Cash)", Type: domainFinance.AccountTypeAsset, IsActive: true},
		{Code: "1110", Name: "เงินฝากธนาคาร (Bank)", Type: domainFinance.AccountTypeAsset, IsActive: true},
		{Code: "1200", Name: "ลูกหนี้การค้า (Accounts Receivable)", Type: domainFinance.AccountTypeAsset, IsActive: true},
		{Code: "1300", Name: "สินค้าคงเหลือ (Inventory)", Type: domainFinance.AccountTypeAsset, IsActive: true},
		{Code: "2000", Name: "เจ้าหนี้การค้า/GRNI (Accounts Payable / GRNI)", Type: domainFinance.AccountTypeLiability, IsActive: true},
		{Code: "2100", Name: "ภาษีขาย (VAT Output)", Type: domainFinance.AccountTypeLiability, IsActive: true},
		{Code: "3000", Name: "ทุน / ส่วนของเจ้าของ (Owner's Equity)", Type: domainFinance.AccountTypeEquity, IsActive: true},
		{Code: "4000", Name: "รายได้จากการขาย (Sales Revenue)", Type: domainFinance.AccountTypeRevenue, IsActive: true},
		{Code: "5000", Name: "ต้นทุนขาย (Cost of Goods Sold)", Type: domainFinance.AccountTypeExpense, IsActive: true},
		{Code: "5100", Name: "รับคืนและส่วนลดจ่าย (Sales Return)", Type: domainFinance.AccountTypeExpense, IsActive: true},
		{Code: "6000", Name: "ค่าใช้จ่ายในการดำเนินงาน (Operating Expense)", Type: domainFinance.AccountTypeExpense, IsActive: true},
	}

	for _, acc := range accounts {
		if err := db.Create(&acc).Error; err != nil {
			log.Printf("[WARN] Failed to seed account %s: %v", acc.Code, err)
		}
	}
	log.Println("[INFO] Chart of Accounts seed complete")
}
