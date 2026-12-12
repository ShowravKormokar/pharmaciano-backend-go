package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidateDemandForecastMapsValidatedPointsToRequestedScope(t *testing.T) {
	branchID := uuid.New()
	run := &AIRun{
		ID: uuid.New(), OrganizationID: uuid.New(), RequestedScopeType: ScopeBranch,
		RequestedScopeID: &branchID, PeriodTo: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		HorizonDays: 2,
	}
	output := `[
		{"forecast_date":"2026-12-02","predicted_units":"12.5","lower_bound":"10","upper_bound":"15","confidence_level":"0.8","confidence_method":"historical_interval","unit_code":"tablet"},
		{"forecast_date":"2026-12-03","predicted_units":"13","lower_bound":"11","upper_bound":"16","confidence_method":"historical_interval","unit_code":"tablet"}
	]`

	points, err := validateDemandForecast([]byte(output), run)
	if err != nil {
		t.Fatalf("validate demand forecast: %v", err)
	}
	if len(points) != 2 || points[0].BranchID == nil || *points[0].BranchID != branchID {
		t.Fatalf("validated forecast dimensions are wrong: %+v", points)
	}
	if points[0].PredictedUnits != Decimal("12.5") ||
		points[0].ForecastDate.Format("2006-01-02") != "2026-12-02" {
		t.Fatalf("validated forecast values are wrong: %+v", points[0])
	}
}

func TestValidateDemandForecastRejectsUnsafeOrInconsistentOutput(t *testing.T) {
	run := &AIRun{
		ID: uuid.New(), OrganizationID: uuid.New(), RequestedScopeType: ScopeOrganization,
		PeriodTo: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), HorizonDays: 1,
	}
	tests := []struct {
		name   string
		output string
	}{
		{
			name:   "outside horizon",
			output: `[{"forecast_date":"2026-12-10","predicted_units":"1","lower_bound":"1","upper_bound":"1","confidence_method":"x","unit_code":"tablet"}]`,
		},
		{
			name:   "invalid bounds",
			output: `[{"forecast_date":"2026-12-02","predicted_units":"1","lower_bound":"2","upper_bound":"3","confidence_method":"x","unit_code":"tablet"}]`,
		},
		{
			name:   "unknown field",
			output: `[{"forecast_date":"2026-12-02","predicted_units":"1","lower_bound":"0","upper_bound":"2","confidence_method":"x","unit_code":"tablet","action":"purchase"}]`,
		},
		{
			name:   "bad decimal",
			output: `[{"forecast_date":"2026-12-02","predicted_units":"NaN","lower_bound":"0","upper_bound":"2","confidence_method":"x","unit_code":"tablet"}]`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := validateDemandForecast([]byte(test.output), run)
			if err == nil {
				t.Fatal("expected invalid forecast to be rejected")
			}
		})
	}

	_, err := validateDemandForecast([]byte(strings.Repeat("x", 65*1024)), run)
	if err == nil {
		t.Fatal("expected oversized output to be rejected")
	}
}
