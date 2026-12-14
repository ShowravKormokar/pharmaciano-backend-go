package report

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNeutralizeFormula(t *testing.T) {
	for _, in := range []string{"=1+1", " +SUM(A1:A2)", "\t@cmd", "-2", "@echo"} {
		if got := neutralizeFormula(in); len(got) == 0 || got[0] != '\'' {
			t.Fatalf("neutralizeFormula(%q)=%q", in, got)
		}
	}
	if got := neutralizeFormula("Normal medicine"); got != "Normal medicine" {
		t.Fatalf("unexpected ordinary value: %q", got)
	}
}

func TestScopeJSONIsValidObject(t *testing.T) {
	org := uuid.New()
	branch := uuid.New()
	scope := ReadScope{OrganizationID: org, BranchIDs: []uuid.UUID{branch}}
	b, err := scope.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("scope snapshot is not valid JSON: %v", err)
	}
	if parsed["organization_id"] != org.String() {
		t.Fatalf("unexpected organization: %#v", parsed["organization_id"])
	}
}

func TestParseDateRangeUsesExclusiveEnd(t *testing.T) {
	from, to, err := parseDateRange("2026-01-01", "2026-01-02", 90)
	if err != nil {
		t.Fatal(err)
	}
	if from.Location() != time.UTC || to.Location() != time.UTC {
		t.Fatalf("date boundaries must be UTC: %v %v", from, to)
	}
	if to.Sub(from) != 24*time.Hour {
		t.Fatalf("unexpected range: %v", to.Sub(from))
	}
	if _, _, err := parseDateRange("2026-01-02", "2026-01-01", 90); err == nil {
		t.Fatal("reversed range accepted")
	}
}
