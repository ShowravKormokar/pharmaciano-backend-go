package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"backend/internal/platform/outbox"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type reportServiceFunc func(context.Context, string, string) error

func (f reportServiceFunc) Execute(ctx context.Context, organizationID, jobID string) error {
	return f(ctx, organizationID, jobID)
}

func TestReportTaskRejectsPayloadForDifferentOrganization(t *testing.T) {
	eventOrganizationID := uuid.New()
	payloadOrganizationID := uuid.New()
	payload, err := json.Marshal(map[string]string{
		"job_id":       uuid.NewString(),
		"organization": payloadOrganizationID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}

	executed := false
	handler, err := NewReportTaskHandler(reportServiceFunc(func(context.Context, string, string) error {
		executed = true
		return nil
	}), zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}

	err = handler(context.Background(), outbox.Event{
		ID:             uuid.New(),
		OrganizationID: eventOrganizationID,
		EventType:      "report.requested",
		SchemaVersion:  1,
		Payload:        payload,
	})
	if err == nil {
		t.Fatal("expected mismatched organization to be rejected")
	}
	if executed {
		t.Fatal("report service executed for a mismatched organization")
	}
}

func TestReportTaskPassesValidatedIDsToService(t *testing.T) {
	organizationID, jobID := uuid.New(), uuid.New()
	payload, err := json.Marshal(map[string]string{
		"job_id":       jobID.String(),
		"organization": organizationID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}

	handler, err := NewReportTaskHandler(reportServiceFunc(func(_ context.Context, gotOrganizationID, gotJobID string) error {
		if gotOrganizationID != organizationID.String() || gotJobID != jobID.String() {
			t.Fatalf("Execute(%q, %q) received unexpected IDs", gotOrganizationID, gotJobID)
		}
		return nil
	}), zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}

	err = handler(context.Background(), outbox.Event{
		ID:             uuid.New(),
		OrganizationID: organizationID,
		EventType:      "report.requested",
		SchemaVersion:  1,
		Payload:        payload,
	})
	if err != nil {
		t.Fatalf("handler returned unexpected error: %v", err)
	}
}

func TestNewReportTaskHandlerRequiresService(t *testing.T) {
	if _, err := NewReportTaskHandler(nil, zap.NewNop()); err == nil {
		t.Fatal("expected nil service to be rejected")
	}
}

func TestReportTaskReturnsServiceError(t *testing.T) {
	serviceErr := errors.New("service failed")
	organizationID, jobID := uuid.New(), uuid.New()
	payload, err := json.Marshal(map[string]string{
		"job_id":       jobID.String(),
		"organization": organizationID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}

	handler, err := NewReportTaskHandler(reportServiceFunc(func(context.Context, string, string) error {
		return serviceErr
	}), zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}

	err = handler(context.Background(), outbox.Event{
		ID:             uuid.New(),
		OrganizationID: organizationID,
		EventType:      "report.requested",
		SchemaVersion:  1,
		Payload:        payload,
	})
	if !errors.Is(err, serviceErr) {
		t.Fatalf("handler error = %v, want %v", err, serviceErr)
	}
}
