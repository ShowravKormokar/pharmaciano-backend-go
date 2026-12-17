package ledger

import "testing"

func TestPackageCompiles(t *testing.T) {
	// smoke test: package builds
}

func TestValidateAccountTypeAndNormalSide(t *testing.T) {
	valid := []struct {
		accountType AccountType
		normalSide  NormalSide
	}{
		{AccountTypeAsset, NormalSideDebit},
		{AccountTypeExpense, NormalSideDebit},
		{AccountTypeLiability, NormalSideCredit},
		{AccountTypeEquity, NormalSideCredit},
		{AccountTypeRevenue, NormalSideCredit},
	}
	for _, tc := range valid {
		if err := validateAccountTypeAndNormalSide(tc.accountType, tc.normalSide); err != nil {
			t.Fatalf("expected %s/%s to be valid: %v", tc.accountType, tc.normalSide, err)
		}
	}

	if err := validateAccountTypeAndNormalSide(AccountTypeAsset, NormalSideCredit); err == nil {
		t.Fatal("asset account with credit normal side must be rejected")
	}
}

func TestLedgerSourceAllowLists(t *testing.T) {
	if !isAllowedLedgerSourceType(JournalSourceSale) {
		t.Fatal("sale must be an allowed ledger source")
	}
	if isAllowedLedgerSourceType(JournalSourceModule("arbitrary")) {
		t.Fatal("arbitrary ledger source must be rejected")
	}
	if !isAllowedPostingKind("recognition") {
		t.Fatal("recognition must be an allowed posting kind")
	}
	if isAllowedPostingKind("arbitrary") {
		t.Fatal("arbitrary posting kind must be rejected")
	}
}
