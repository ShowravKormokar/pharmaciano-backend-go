package notification

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"backend/internal/platform/outbox"
)

func TestValidateActionURL(t *testing.T) {
	valid := []string{"/settings/system", "/inventory/items/123"}
	for _, value := range valid {
		if got, err := validateActionURL(value); err != nil || got != value {
			t.Fatalf("validateActionURL(%q) = %q, %v", value, got, err)
		}
	}
	invalid := []string{
		"https://example.com/path",
		"//example.com/path",
		"/../secret",
		"/settings\\system",
		"/javascript:alert(1)",
	}
	for _, value := range invalid {
		if _, err := validateActionURL(value); err == nil {
			t.Fatalf("validateActionURL(%q) unexpectedly succeeded", value)
		}
	}
}

func TestContainsControl(t *testing.T) {
	if !containsControl("safe\nunsafe") {
		t.Fatal("expected newline to be rejected")
	}
	if containsControl("safe text") {
		t.Fatal("ordinary text unexpectedly rejected")
	}
}

func TestBranchVisibilityPredicate(t *testing.T) {
	predicate, args := branchVisibilityPredicate("n", nil, []any{uuid.New()})
	if predicate != "TRUE" {
		t.Fatalf("empty branch scope predicate = %q", predicate)
	}
	if len(args) != 1 {
		t.Fatalf("empty branch scope changed argument count: %d", len(args))
	}

	branchID := uuid.New()
	predicate, args = branchVisibilityPredicate("n", []uuid.UUID{branchID}, []any{"org", "user", "now"})
	if predicate != "(n.branch_id IS NULL OR n.branch_id = ANY($4::uuid[]))" {
		t.Fatalf("branch scope predicate = %q", predicate)
	}
	if len(args) != 4 {
		t.Fatalf("branch scope argument count = %d, want 4", len(args))
	}
	ids, ok := args[3].([]uuid.UUID)
	if !ok || len(ids) != 1 || ids[0] != branchID {
		t.Fatalf("branch scope arguments = %#v", args[3])
	}
}

func TestBuildAIForecastNotification(t *testing.T) {
	runID := uuid.New()
	event := outbox.Event{
		ID:               uuid.New(),
		OrganizationID:   uuid.New(),
		SourceModule:     "ai",
		AggregateType:    "ai_run",
		AggregateID:      runID,
		AggregateVersion: 1,
		EventType:        aiForecastCompletedEvent,
		SchemaVersion:    1,
		Payload:          json.RawMessage(`{"run_id":"` + runID.String() + `","requested_by_user_id":"` + uuid.New().String() + `","forecast_type":"demand"}`),
		OccurredAt:       time.Now().UTC(),
	}
	got, payload, err := buildAIForecastNotification(event)
	if err != nil {
		t.Fatalf("build completion notification: %v", err)
	}
	if got.category != "ai.forecast_ready" || got.message != "Your requested forecast is ready." {
		t.Fatalf("unexpected notification mapping: %+v", got)
	}
	if payload.RunID != runID {
		t.Fatalf("run id = %s, want %s", payload.RunID, runID)
	}

	event.Payload = json.RawMessage(`{"run_id":"` + runID.String() + `","requested_by_user_id":"` + uuid.New().String() + `","forecast_type":"demand","secret":"no"}`)
	if _, _, err := buildAIForecastNotification(event); err == nil {
		t.Fatal("event with an unknown payload field was accepted")
	}
}
