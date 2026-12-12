package ai

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFeatureSnapshotBuildIsOrderIndependentAndScopeBound(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	branchID := uuid.New()
	rows := []FeatureRow{
		{BranchID: &branchID, Date: now.AddDate(0, 0, -1), Metrics: map[string]any{"units_sold": 3}},
		{BranchID: &branchID, Date: now.AddDate(0, 0, -2), Metrics: map[string]any{"units_sold": 5}},
	}
	input := FeatureBuildInput{
		OrganizationID: uuid.New(), ScopeType: ScopeBranch, ScopeID: &branchID,
		Datasets:         []DatasetRef{{Name: "sales_daily", Version: "v1"}},
		FeatureSchemaVer: "v1", PeriodFrom: now.AddDate(0, 0, -30),
		PeriodTo: now, HorizonDays: 7, DataCutoffAt: now,
		Rows: rows,
	}
	builder := NewFeatureSnapshotBuilder(func() time.Time { return now })
	first, err := builder.Build(input)
	if err != nil {
		t.Fatalf("build first snapshot: %v", err)
	}
	input.Rows = []FeatureRow{rows[1], rows[0]}
	second, err := builder.Build(input)
	if err != nil {
		t.Fatalf("build reordered snapshot: %v", err)
	}
	if first.Checksum != second.Checksum {
		t.Fatalf("row ordering changed checksum: %s != %s", first.Checksum, second.Checksum)
	}
	if !ImmutabilityCheck(first.Snapshot) {
		t.Fatal("snapshot checksum did not validate")
	}

	otherBranch := uuid.New()
	input.Rows = []FeatureRow{{BranchID: &otherBranch, Date: now, Metrics: map[string]any{"units_sold": 1}}}
	if _, err := builder.Build(input); err == nil {
		t.Fatal("expected out-of-scope feature row to be rejected")
	}
}
