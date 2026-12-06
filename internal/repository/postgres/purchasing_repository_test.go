package postgres_test

import (
	"context"
	"testing"

	domainPurchasing "chawy-erp-api/internal/domain/purchasing"
	domainStock "chawy-erp-api/internal/domain/stock"
	"chawy-erp-api/internal/repository/postgres"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFindAllGoodsIssues_ReturnsOutMovementsWithoutPreloadError(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&domainStock.StockMovement{}))

	movements := []domainStock.StockMovement{
		{
			SKUID:       1,
			SKUCode:     "SKU-IN-01",
			WarehouseID: 1,
			Type:        domainStock.MovementIn,
			Quantity:    10,
			Note:        "Received",
		},
		{
			SKUID:       2,
			SKUCode:     "SKU-OUT-01",
			WarehouseID: 1,
			Type:        domainStock.MovementOut,
			Quantity:    3,
			Note:        "Issued 1",
		},
		{
			SKUID:       3,
			SKUCode:     "SKU-OUT-02",
			WarehouseID: 1,
			Type:        domainStock.MovementOut,
			Quantity:    5,
			Note:        "Issued 2",
		},
	}
	require.NoError(t, db.Create(&movements).Error)

	repo := postgres.NewPurchasingRepository(db)
	items, total, err := repo.FindAllGoodsIssues(context.Background(), domainPurchasing.GoodsIssueQuery{
		Page:  1,
		Limit: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, items, 2)
	assert.Equal(t, "SKU-OUT-02", items[0].SKUCode)
	assert.Equal(t, "SKU-OUT-01", items[1].SKUCode)
}
