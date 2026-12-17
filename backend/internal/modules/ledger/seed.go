package ledger

import (
	"context"

	"github.com/google/uuid"

	"backend/internal/platform/db"
)

// SeedSystemAccounts inserts the minimal default chart of accounts for an
// organization if none exist. Idempotent: skips when accounts already present.
func SeedSystemAccounts(ctx context.Context, database *db.DB, orgID uuid.UUID) error {
	repo := NewRepository(database)
	existing, err := repo.ListAccounts(ctx, orgID, nil, "", "", 1, 0)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil
	}
	defaults := []struct {
		code        string
		name        string
		accountType string
		normalSide  string
		isSystem    bool
		isControl   bool
	}{
		{"1000", "Cash", "asset", "debit", true, false},
		{"1100", "Accounts Receivable", "asset", "debit", true, true},
		{"1200", "Inventory", "asset", "debit", true, true},
		{"2000", "Accounts Payable", "liability", "credit", true, true},
		{"2100", "Tax Payable", "liability", "credit", true, true},
		{"3000", "Equity", "equity", "credit", true, false},
		{"4000", "Sales Revenue", "revenue", "credit", true, false},
		{"5000", "Cost of Goods Sold", "expense", "debit", true, false},
	}
	for _, d := range defaults {
		var controlKind *string
		if d.isControl {
			kind := map[string]string{
				"1100": "accounts_receivable",
				"1200": "inventory",
				"2000": "accounts_payable",
				"2100": "tax_payable",
			}[d.code]
			controlKind = &kind
		}
		a := &ChartOfAccount{
			OrganizationID:     orgID,
			Code:               d.code,
			Name:               d.name,
			AccountType:        AccountType(d.accountType),
			NormalSide:         NormalSide(d.normalSide),
			IsSystem:           d.isSystem,
			IsActive:           true,
			IsPostable:         true,
			IsControlAccount:   d.isControl,
			ControlAccountKind: controlKind,
		}
		if _, err := repo.InsertAccount(ctx, a); err != nil {
			return err
		}
	}
	return nil
}
