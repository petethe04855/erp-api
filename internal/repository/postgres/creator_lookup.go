package postgres

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// fetchCreatorNamesByRowID resolves the display name of the user referenced by
// <table>.created_by for each given row ID. Display priority:
//  1. users.name
//  2. users.firstname + " " + users.lastname
//  3. users.email
func fetchCreatorNamesByRowID(db *gorm.DB, ctx context.Context, tableName string, rowIDs []uint) map[uint]string {
	result := make(map[uint]string)
	if db == nil || len(rowIDs) == 0 {
		return result
	}

	// Deduplicate row IDs before querying.
	uniqueIDs := make([]uint, 0, len(rowIDs))
	seen := make(map[uint]struct{}, len(rowIDs))
	for _, id := range rowIDs {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return result
	}

	type creatorRow struct {
		RowID     uint   `gorm:"column:row_id"`
		Name      string `gorm:"column:name"`
		Firstname string `gorm:"column:firstname"`
		Lastname  string `gorm:"column:lastname"`
		Email     string `gorm:"column:email"`
	}

	var rows []creatorRow
	err := db.WithContext(ctx).
		Table(tableName+" AS t").
		Select("t.id AS row_id, COALESCE(u.name, '') AS name, COALESCE(u.firstname, '') AS firstname, COALESCE(u.lastname, '') AS lastname, COALESCE(u.email, '') AS email").
		Joins("LEFT JOIN users u ON u.id = t.created_by").
		Where("t.id IN ? AND t.created_by IS NOT NULL", uniqueIDs).
		Scan(&rows).Error
	if err != nil {
		return result
	}

	for _, row := range rows {
		display := strings.TrimSpace(row.Name)
		if display == "" {
			display = strings.TrimSpace(strings.TrimSpace(row.Firstname) + " " + strings.TrimSpace(row.Lastname))
		}
		if display == "" {
			display = strings.TrimSpace(row.Email)
		}
		if display != "" {
			result[row.RowID] = display
		}
	}

	return result
}
