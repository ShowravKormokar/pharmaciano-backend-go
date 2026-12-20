package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"backend/internal/platform/outbox"
)

// ReportTaskHandler handles the outbox "report.requested" event by executing
// the corresponding report generation job. Registered on the outbox registry
// when the report module is enabled (REPORT_CONTRACT §22).
type ReportTaskHandler struct {
	svc ReportService
	log *zap.Logger
}

// ReportService is the subset of report.Service needed by the task handler.
type ReportService interface {
	Execute(ctx context.Context, organizationID, jobID string) error
}

// NewReportTaskHandler constructs a handler for report generation outbox events.
func NewReportTaskHandler(svc ReportService, log *zap.Logger) (outbox.Handler, error) {
	if svc == nil {
		return nil, errors.New("report task handler: service is required")
	}
	if log == nil {
		log = zap.NewNop()
	}
	h := &ReportTaskHandler{svc: svc, log: log}
	return h.Handle, nil
}

// Handle processes a single report.requested outbox event.
func (h *ReportTaskHandler) Handle(ctx context.Context, event outbox.Event) error {
	if event.EventType != "report.requested" {
		return fmt.Errorf("report task: unexpected event type %q", event.EventType)
	}
	if event.SchemaVersion != 1 {
		return fmt.Errorf("report task: unsupported event schema version %d", event.SchemaVersion)
	}
	if event.OrganizationID == uuid.Nil {
		return errors.New("report task: event organization is required")
	}

	var payload struct {
		JobID        string `json:"job_id"`
		Organization string `json:"organization"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("report task: decode payload: %w", err)
	}
	if payload.JobID == "" {
		return fmt.Errorf("report task: missing job_id in payload")
	}
	jobID, err := uuid.Parse(payload.JobID)
	if err != nil {
		return fmt.Errorf("report task: invalid job_id in payload: %w", err)
	}
	organizationID, err := uuid.Parse(payload.Organization)
	if err != nil {
		return fmt.Errorf("report task: invalid organization in payload: %w", err)
	}
	if organizationID != event.OrganizationID {
		return errors.New("report task: payload organization does not match outbox event")
	}
	if err := h.svc.Execute(ctx, organizationID.String(), jobID.String()); err != nil {
		h.log.Error("report task execution failed",
			zap.String("event_id", event.ID.String()),
			zap.String("job_id", jobID.String()),
			zap.Error(err),
		)
		return err
	}
	h.log.Info("report task executed",
		zap.String("event_id", event.ID.String()),
		zap.String("job_id", jobID.String()),
	)
	return nil
}
